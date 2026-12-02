package protocol

import "fmt"

const ProtocolVersion uint16 = 1

// IsCompatible checks if a remote peer's protocol version is supported.
func IsCompatible(remoteVersion uint16) bool {
	return remoteVersion == ProtocolVersion
}

// NegotiateVersion selects a mutually supported protocol version.
func NegotiateVersion(local, remote uint16) (uint16, error) {
	if local == ProtocolVersion && remote == ProtocolVersion {
		return ProtocolVersion, nil
	}
	return 0, fmt.Errorf("incompatible protocol versions: local=%d remote=%d", local, remote)
}
