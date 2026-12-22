package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image/png"
	"regexp"
	"strconv"
	"strings"
)

// The frozen 128px thumbnail and its settings travel atomically through the
// existing owner-scoped bot profile. Never publish it in the system file pool.
const maxJellyAvatar = 48 << 10

var jellySettings = regexp.MustCompile(`^jelly:1:([0-9A-F]{6}):[0-8]:(-?[0-9]{1,5}):(-?[0-9]{1,4}):`)

func validJellyAvatar(value string, ella bool) bool {
	if len(value) > maxJellyAvatar {
		return false
	}
	parts := jellySettings.FindStringSubmatch(value)
	if parts == nil || (!ella && parts[1] == "6068DE") {
		return false
	}
	yaw, _ := strconv.Atoi(parts[2])
	pitch, _ := strconv.Atoi(parts[3])
	if yaw < -18000 || yaw > 18000 || pitch < -9000 || pitch > 9000 {
		return false
	}
	encoded := value[len(parts[0]):]
	if strings.ContainsAny(encoded, "\r\n") {
		return false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) < 33 || data[24] != 8 || data[25] != 6 {
		return false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 128 || cfg.Height != 128 {
		return false
	}
	// Do not accept animation, arbitrary metadata chunks or appended content.
	for offset := 8; offset < len(data); {
		if len(data)-offset < 12 {
			return false
		}
		switch string(data[offset+4 : offset+8]) {
		case "IHDR", "IDAT", "IEND":
		default:
			return false
		}
		size := binary.BigEndian.Uint32(data[offset:])
		if size > uint32(len(data)-offset-12) {
			return false
		}
		offset += int(size) + 12
	}
	r := bytes.NewReader(data)
	_, err = png.Decode(r)
	return err == nil && r.Len() == 0
}

// Legacy file references stay valid even for clients without a photo renderer.
func (a *app) paiAvatarAsset(value string, ella bool) avatarAsset {
	if !strings.HasPrefix(value, "jelly:") {
		return a.avatarAsset(value)
	}
	fallback := defaultBotAvatarID
	if ella {
		fallback = ellaAvatarID
	}
	asset := a.avatarAsset(fallback)
	asset.ID = value
	return asset
}
