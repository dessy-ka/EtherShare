package storage

import (
	"database/sql"
	"time"
)

// Device represents a known peer device record in SQLite.
type Device struct {
	ID                   int64     `json:"id"`
	DeviceID             string    `json:"device_id"`
	DeviceName           string    `json:"device_name"`
	Platform             string    `json:"platform"`
	PublicKeyFingerprint string    `json:"public_key_fingerprint"`
	LastSeen             time.Time `json:"last_seen"`
	CreatedAt            time.Time `json:"created_at"`
}

// TrustedDevice represents a paired and trusted peer in SQLite.
type TrustedDevice struct {
	ID          int64     `json:"id"`
	DeviceID    string    `json:"device_id"`
	DeviceName  string    `json:"device_name"`
	Fingerprint string    `json:"fingerprint"`
	TrustedAt   time.Time `json:"trusted_at"`
	Nickname    string    `json:"nickname"`
	AutoAccept  bool      `json:"auto_accept"`
	Status      string    `json:"status"`
}

// DeviceStore provides CRUD operations for devices and trusted_devices.
type DeviceStore struct {
	db *Database
}

// NewDeviceStore creates a DeviceStore backed by db.
func NewDeviceStore(db *Database) *DeviceStore {
	return &DeviceStore{db: db}
}

func (s *DeviceStore) UpsertDevice(d Device) error {
	if d.Platform == "" {
		d.Platform = "windows"
	}
	if d.LastSeen.IsZero() {
		d.LastSeen = time.Now().UTC()
	}
	_, err := s.db.DB().Exec(`
		INSERT INTO devices (device_id, device_name, platform, public_key_fingerprint, last_seen)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			device_name = excluded.device_name,
			platform = excluded.platform,
			public_key_fingerprint = COALESCE(NULLIF(excluded.public_key_fingerprint, ''), devices.public_key_fingerprint),
			last_seen = excluded.last_seen
	`, d.DeviceID, d.DeviceName, d.Platform, d.PublicKeyFingerprint, d.LastSeen)
	return err
}

func (s *DeviceStore) GetDevice(deviceID string) (*Device, error) {
	row := s.db.DB().QueryRow(`
		SELECT id, device_id, device_name, COALESCE(platform,''), COALESCE(public_key_fingerprint,''),
		       COALESCE(last_seen, CURRENT_TIMESTAMP), created_at
		FROM devices WHERE device_id = ?
	`, deviceID)

	var d Device
	if err := row.Scan(&d.ID, &d.DeviceID, &d.DeviceName, &d.Platform, &d.PublicKeyFingerprint, &d.LastSeen, &d.CreatedAt); err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *DeviceStore) GetAllDevices() ([]Device, error) {
	rows, err := s.db.DB().Query(`
		SELECT id, device_id, device_name, COALESCE(platform,''), COALESCE(public_key_fingerprint,''),
		       COALESCE(last_seen, CURRENT_TIMESTAMP), created_at
		FROM devices ORDER BY last_seen DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.DeviceID, &d.DeviceName, &d.Platform, &d.PublicKeyFingerprint, &d.LastSeen, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *DeviceStore) AddTrustedDevice(deviceID, deviceName, fingerprint, nickname string) error {
	if err := s.UpsertDevice(Device{
		DeviceID:             deviceID,
		DeviceName:           deviceName,
		PublicKeyFingerprint: fingerprint,
		LastSeen:             time.Now().UTC(),
	}); err != nil {
		return err
	}

	_, err := s.db.DB().Exec(`
		INSERT INTO trusted_devices (device_id, trusted_at, nickname, status)
		VALUES (?, ?, ?, 'active')
		ON CONFLICT(device_id) DO UPDATE SET
			trusted_at = excluded.trusted_at,
			nickname = COALESCE(NULLIF(excluded.nickname, ''), trusted_devices.nickname),
			status = 'active'
	`, deviceID, time.Now().UTC(), nickname)
	return err
}

func (s *DeviceStore) RemoveTrustedDevice(deviceID string) error {
	_, err := s.db.DB().Exec(`DELETE FROM trusted_devices WHERE device_id = ?`, deviceID)
	return err
}

func (s *DeviceStore) GetTrustedDevices() ([]TrustedDevice, error) {
	rows, err := s.db.DB().Query(`
		SELECT t.id, t.device_id, d.device_name, COALESCE(d.public_key_fingerprint,''),
		       t.trusted_at, COALESCE(t.nickname,''), t.auto_accept, t.status
		FROM trusted_devices t
		JOIN devices d ON d.device_id = t.device_id
		WHERE t.status = 'active'
		ORDER BY t.trusted_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TrustedDevice
	for rows.Next() {
		var td TrustedDevice
		if err := rows.Scan(&td.ID, &td.DeviceID, &td.DeviceName, &td.Fingerprint, &td.TrustedAt, &td.Nickname, &td.AutoAccept, &td.Status); err != nil {
			return nil, err
		}
		out = append(out, td)
	}
	return out, rows.Err()
}

func (s *DeviceStore) IsTrusted(deviceID string) bool {
	var status string
	err := s.db.DB().QueryRow(`SELECT status FROM trusted_devices WHERE device_id = ?`, deviceID).Scan(&status)
	if err == sql.ErrNoRows || err != nil {
		return false
	}
	return status == "active"
}
