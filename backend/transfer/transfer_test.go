package transfer

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"ethershare/backend/connection"
	"ethershare/backend/files"
	"ethershare/backend/protocol"
	"github.com/google/uuid"
)

func TestSendAndReceiveRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	dstDir := filepath.Join(tmp, "dst")
	tmpDir := filepath.Join(tmp, "tmp")
	_ = os.MkdirAll(srcDir, 0o755)

	srcFile := filepath.Join(srcDir, "sample.bin")
	payload := make([]byte, 300*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	manifest, err := files.BuildManifest("sender-1", "PC-A", []string{srcFile})
	if err != nil {
		t.Fatal(err)
	}

	tr := &Transfer{
		ID:         manifest.TransferID,
		PeerID:     "receiver-1",
		PeerName:   "PC-B",
		Direction:  "send",
		TotalBytes: manifest.TotalSize,
		Files: []TransferFile{
			{
				ID:           manifest.Files[0].FileID,
				Name:         "sample.bin",
				RelativePath: manifest.Files[0].RelativePath,
				SourcePath:   manifest.SourcePaths[manifest.Files[0].FileID],
				Size:         manifest.Files[0].SizeBytes,
				SHA256:       manifest.Files[0].SHA256,
			},
		},
	}

	offer := &protocol.FileOfferMessage{
		TransferID:      manifest.TransferID,
		SenderID:        manifest.SenderID,
		SenderName:      manifest.SenderName,
		ProtocolVersion: manifest.ProtocolVersion,
		Files:           manifest.Files,
		TotalSize:       manifest.TotalSize,
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	errCh := make(chan error, 2)
	var res *TransferResult

	go func() {
		rc := NewReceiver(dstDir, tmpDir, "rename", nil)
		r, err := rc.Receive(context.Background(), c2, offer, nil, nil)
		res = r
		errCh <- err
	}()

	go func() {
		sn := NewSender(64*1024, nil)
		errCh <- sn.SendSession(context.Background(), connection.NewSession(c1, "outbound", nil), tr, nil, nil)
	}()

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("transfer failed: %v", err)
		}
	}

	if res == nil || res.FilesReceived != 1 {
		t.Fatalf("expected 1 received file, got %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "sample.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(payload) {
		t.Fatalf("size mismatch: got %d, want %d", len(got), len(payload))
	}
}

func TestResumeFromPartialOffset(t *testing.T) {
	tmp := t.TempDir()
	srcFile := filepath.Join(tmp, "resume.bin")
	dstDir := filepath.Join(tmp, "dst")
	tmpDir := filepath.Join(tmp, "tmp")

	payload := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := files.BuildManifest("s1", "A", []string{srcFile})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-seed a partial temp file with the first 10 bytes
	sw, err := files.NewSafeWriter(dstDir, tmpDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	tf, _, err := sw.CreateTempFile(manifest.TransferID, manifest.Files[0].FileID, manifest.Files[0].RelativePath, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tf.Write(payload[:10]); err != nil {
		t.Fatal(err)
	}
	// Close handle directly by calling Abort? No, keep file on disk; just open/write directly:
	_ = tf
	partialPath := sw.TempPathFor(manifest.TransferID, manifest.Files[0].FileID, manifest.Files[0].RelativePath)
	if err := os.WriteFile(partialPath, payload[:10], 0o600); err != nil {
		t.Fatal(err)
	}

	offer := &protocol.FileOfferMessage{
		TransferID:      manifest.TransferID,
		SenderID:        manifest.SenderID,
		SenderName:      manifest.SenderName,
		ProtocolVersion: manifest.ProtocolVersion,
		Files:           manifest.Files,
		TotalSize:       manifest.TotalSize,
	}

	rc := NewReceiver(dstDir, tmpDir, "overwrite", nil)
	offsets := rc.ComputeResumeOffsets(offer)
	if offsets[manifest.Files[0].FileID] != 10 {
		t.Fatalf("expected resume offset 10, got %d", offsets[manifest.Files[0].FileID])
	}

	tr := &Transfer{
		ID:         manifest.TransferID,
		PeerID:     "r1",
		PeerName:   "B",
		Direction:  "send",
		TotalBytes: manifest.TotalSize,
		Files: []TransferFile{
			{
				ID:           manifest.Files[0].FileID,
				Name:         "resume.bin",
				RelativePath: manifest.Files[0].RelativePath,
				SourcePath:   manifest.SourcePaths[manifest.Files[0].FileID],
				Size:         manifest.Files[0].SizeBytes,
				SHA256:       manifest.Files[0].SHA256,
			},
		},
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	errCh := make(chan error, 2)
	go func() {
		_, err := rc.Receive(context.Background(), c2, offer, offsets, nil)
		errCh <- err
	}()
	go func() {
		sn := NewSender(DefaultChunkSize, nil)
		errCh <- sn.Send(context.Background(), c1, tr, offsets, nil)
	}()

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("resumed transfer failed: %v", err)
		}
	}

	got, err := os.ReadFile(filepath.Join(dstDir, "resume.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("resumed content mismatch: got %q, want %q", string(got), string(payload))
	}
}

func TestTempPathNoCollision(t *testing.T) {
	sw, err := files.NewSafeWriter(t.TempDir(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tid := uuid.NewString()
	p1 := sw.TempPathFor(tid, 1, "a/b_c.txt")
	p2 := sw.TempPathFor(tid, 2, "a_b/c.txt")
	if p1 == p2 {
		t.Fatalf("expected distinct temp paths, both were %s", p1)
	}
}

func TestReceiverPausePreservesPartialAndClosesFile(t *testing.T) {
	tmp := t.TempDir()
	source := filepath.Join(tmp, "pause.bin")
	payload := []byte("0123456789abcdef")
	if err := os.WriteFile(source, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err := files.BuildManifest("sender", "PC", []string{source})
	if err != nil {
		t.Fatal(err)
	}
	offer := &protocol.FileOfferMessage{TransferID: manifest.TransferID, SenderID: manifest.SenderID, ProtocolVersion: manifest.ProtocolVersion, Files: manifest.Files, TotalSize: manifest.TotalSize}
	dstDir, tempDir := filepath.Join(tmp, "dst"), filepath.Join(tmp, "temp")
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	type receiveResult struct{ err error }
	resultCh := make(chan receiveResult, 1)
	go func() {
		rc := NewReceiver(dstDir, tempDir, "rename", nil)
		_, receiveErr := rc.Receive(context.Background(), reader, offer, nil, nil)
		resultCh <- receiveResult{err: receiveErr}
	}()
	fileID := manifest.Files[0].FileID
	writeErr := make(chan error, 1)
	go func() {
		if err := protocol.WriteFrame(writer, &protocol.Frame{MsgType: protocol.MsgFileData, FileID: fileID, Offset: 0, Payload: payload[:7]}); err != nil {
			writeErr <- err
			return
		}
		pause, err := protocol.NewJSONFrame(protocol.MsgTransferPause, manifest.TransferID, protocol.TransferStatusMessage{TransferID: manifest.TransferID, Status: "paused"})
		if err == nil {
			err = protocol.WriteFrame(writer, pause)
		}
		writeErr <- err
	}()
	if err := (<-resultCh).err; !errors.Is(err, ErrTransferPaused) {
		t.Fatalf("Receive error = %v, want ErrTransferPaused", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatal(err)
	}
	sw, err := files.NewSafeWriter(dstDir, tempDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	partialPath := sw.TempPathFor(manifest.TransferID, fileID, manifest.Files[0].RelativePath)
	got, err := os.ReadFile(partialPath)
	if err != nil {
		t.Fatalf("partial file was not preserved or remained open: %v", err)
	}
	if string(got) != string(payload[:7]) {
		t.Fatalf("partial content = %q, want %q", got, payload[:7])
	}
	if offset := sw.PartialOffset(manifest.TransferID, fileID, manifest.Files[0].RelativePath, int64(len(payload))); offset != 7 {
		t.Fatalf("partial offset = %d, want 7", offset)
	}
}

func TestReceiverRetrySkipsAlreadyPublishedFile(t *testing.T) {
	tmp := t.TempDir()
	source := filepath.Join(tmp, "done.bin")
	if err := os.WriteFile(source, []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err := files.BuildManifest("sender", "PC", []string{source})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(tmp, "destination.bin")
	if err := os.WriteFile(destination, []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}
	offer := &protocol.FileOfferMessage{TransferID: manifest.TransferID, SenderID: manifest.SenderID, ProtocolVersion: manifest.ProtocolVersion, Files: manifest.Files, TotalSize: manifest.TotalSize}
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	resultCh := make(chan *TransferResult, 1)
	errCh := make(chan error, 1)
	go func() {
		result, receiveErr := NewReceiver(filepath.Join(tmp, "dst"), filepath.Join(tmp, "temp"), "rename", nil).ReceiveWithCompleted(context.Background(), reader, offer, nil, map[uint32]string{manifest.Files[0].FileID: destination}, nil)
		resultCh <- result
		errCh <- receiveErr
	}()
	complete, err := protocol.NewJSONFrame(protocol.MsgTransferComplete, manifest.TransferID, protocol.TransferStatusMessage{TransferID: manifest.TransferID, Status: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteFrame(writer, complete); err != nil {
		t.Fatal(err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	result := <-resultCh
	if result.FilesReceived != 1 || len(result.SavedPaths) != 1 || result.SavedPaths[0] != destination {
		t.Fatalf("completed retry result = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(tmp, "dst", "done.bin")); !os.IsNotExist(err) {
		t.Fatalf("retry wrote a duplicate file to destination: err=%v", err)
	}
}

func TestPerFileCompletionDoesNotCompleteTheTransfer(t *testing.T) {
	q := NewQueue(2, nil)
	q.Add(&Transfer{ID: "t1", Direction: "receive", State: StateActive})
	q.UpdateProgress(TransferProgress{TransferID: "t1", BytesTransferred: 10, State: StateCompleted})
	if st, _ := q.State("t1"); st != StateActive {
		t.Fatalf("state = %s after one file finished, want active", st)
	}
}
