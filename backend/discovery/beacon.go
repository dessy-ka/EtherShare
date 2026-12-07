package discovery

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

const minBeaconSize = 4 + 2 + 1 + 16 + 2 + 2 + 4 + 16 // 47 bytes

var (
	ErrBeaconTooShort    = errors.New("beacon datagram too short")
	ErrBeaconTooLarge    = errors.New("beacon datagram exceeds maximum size")
	ErrInvalidMagic      = errors.New("invalid beacon magic")
	ErrInvalidVersion    = errors.New("unsupported beacon protocol version")
	ErrInvalidMsgType    = errors.New("invalid beacon message type")
	ErrInvalidNameLen    = errors.New("invalid device name length")
	ErrInvalidPort       = errors.New("invalid TCP port in beacon")
	ErrInvalidDeviceName = errors.New("device name is not valid UTF-8")
)

// EncodeBeacon serializes a BeaconMessage into big-endian wire format.
func EncodeBeacon(msg BeaconMessage) ([]byte, error) {
	nameBytes := []byte(msg.DeviceName)
	if len(nameBytes) == 0 || len(nameBytes) > MaxDeviceNameLen {
		return nil, ErrInvalidNameLen
	}
	if !utf8.Valid(nameBytes) {
		return nil, ErrInvalidDeviceName
	}
	if msg.TCPPort == 0 {
		return nil, ErrInvalidPort
	}

	totalLen := minBeaconSize + len(nameBytes)
	if totalLen > MaxBeaconSize {
		return nil, ErrBeaconTooLarge
	}

	buf := make([]byte, totalLen)
	offset := 0

	copy(buf[offset:offset+4], BeaconMagic[:])
	offset += 4

	binary.BigEndian.PutUint16(buf[offset:offset+2], msg.ProtocolVersion)
	offset += 2

	buf[offset] = byte(msg.MessageType)
	offset++

	copy(buf[offset:offset+16], msg.DeviceID[:])
	offset += 16

	binary.BigEndian.PutUint16(buf[offset:offset+2], uint16(len(nameBytes)))
	offset += 2

	copy(buf[offset:offset+len(nameBytes)], nameBytes)
	offset += len(nameBytes)

	binary.BigEndian.PutUint16(buf[offset:offset+2], msg.TCPPort)
	offset += 2

	binary.BigEndian.PutUint32(buf[offset:offset+4], msg.Capabilities)
	offset += 4

	copy(buf[offset:offset+16], msg.Nonce[:])

	return buf, nil
}

// DecodeBeacon parses and validates a raw UDP discovery datagram.
func DecodeBeacon(data []byte) (*BeaconMessage, error) {
	if len(data) < minBeaconSize {
		return nil, ErrBeaconTooShort
	}
	if len(data) > MaxBeaconSize {
		return nil, ErrBeaconTooLarge
	}

	offset := 0
	var msg BeaconMessage

	copy(msg.Magic[:], data[offset:offset+4])
	offset += 4
	if msg.Magic != BeaconMagic {
		return nil, ErrInvalidMagic
	}

	msg.ProtocolVersion = binary.BigEndian.Uint16(data[offset : offset+2])
	offset += 2

	msg.MessageType = BeaconType(data[offset])
	offset++

	copy(msg.DeviceID[:], data[offset:offset+16])
	offset += 16

	msg.DeviceNameLen = binary.BigEndian.Uint16(data[offset : offset+2])
	offset += 2

	if msg.DeviceNameLen == 0 || msg.DeviceNameLen > MaxDeviceNameLen {
		return nil, ErrInvalidNameLen
	}
	expectedLen := minBeaconSize + int(msg.DeviceNameLen)
	if len(data) != expectedLen {
		return nil, fmt.Errorf("%w: expected %d bytes, got %d", ErrInvalidNameLen, expectedLen, len(data))
	}

	nameBytes := data[offset : offset+int(msg.DeviceNameLen)]
	if !utf8.Valid(nameBytes) {
		return nil, ErrInvalidDeviceName
	}
	msg.DeviceName = string(nameBytes)
	offset += int(msg.DeviceNameLen)

	msg.TCPPort = binary.BigEndian.Uint16(data[offset : offset+2])
	offset += 2

	msg.Capabilities = binary.BigEndian.Uint32(data[offset : offset+4])
	offset += 4

	copy(msg.Nonce[:], data[offset:offset+16])

	if err := ValidateBeacon(&msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

// ValidateBeacon checks semantic constraints on a decoded BeaconMessage.
func ValidateBeacon(msg *BeaconMessage) error {
	if msg.Magic != BeaconMagic {
		return ErrInvalidMagic
	}
	if msg.ProtocolVersion != ProtocolVersion {
		return ErrInvalidVersion
	}
	switch msg.MessageType {
	case BeaconAnnounce, BeaconQuery, BeaconResponse:
	default:
		return ErrInvalidMsgType
	}
	if msg.DeviceNameLen == 0 || msg.DeviceNameLen > MaxDeviceNameLen {
		return ErrInvalidNameLen
	}
	if msg.TCPPort == 0 {
		return ErrInvalidPort
	}
	return nil
}
