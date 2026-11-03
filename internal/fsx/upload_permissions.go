package fsx

import "encoding/binary"

// pkg/sftp v1.13.12 cannot set creation modes through its public API. Add the
// SFTP v3 permissions attribute before sending exclusive OPEN and MKDIR, rather
// than leaving a window of broader access between creation and chmod.
func uploadPermissions(packet []byte) []byte {
	if len(packet) < 17 || (packet[4] != 3 && packet[4] != 14) {
		return packet
	}
	name, ok := packetString(packet[9:])
	if !ok {
		return packet
	}
	offset := 13 + len(name)
	mode := uint32(0o700)
	if packet[4] == 3 { // SSH_FXP_OPEN
		if len(packet) < offset+8 || binary.BigEndian.Uint32(packet[offset:]) != 2|8|32 {
			return packet // Only WRITE | CREAT | EXCL, never other callers' opens.
		}
		offset += 4
		mode = 0o600
	}
	if len(packet) != offset+4 || binary.BigEndian.Uint32(packet[offset:]) != 0 {
		return packet // Preserve explicitly supplied attributes.
	}
	out := make([]byte, len(packet)+4)
	copy(out, packet)
	binary.BigEndian.PutUint32(out, uint32(len(out)-4))
	binary.BigEndian.PutUint32(out[offset:], 4) // SSH_FILEXFER_ATTR_PERMISSIONS
	binary.BigEndian.PutUint32(out[offset+4:], mode)
	return out
}
