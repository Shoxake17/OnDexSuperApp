// Package panelupdate — Windows panel yangilanishlarining imzosi (FF-5,
// ONDEXECOSY-547). Bitta joyda: imzolovchi (`cmd/panelsign`), joylovchi
// (`cmd/r2upload -panel-release`) va panelning o'zi
// (`packages/ondex_support/lib/src/panel_updater.dart`) AYNAN shu xabar
// shaklini ishlatadi.
package panelupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

// PublicKeyB64 — panellarga joylangan ochiq kalit. Dart'dagi nusxa
// (`panel_update_key.dart`) bilan AYNAN bir xil bo'lishi SHART - test
// buni tekshiradi.
const PublicKeyB64 = "RyDjoQKfr+3GEdyNqAfeK+GOlVAmSR1rioKmRFTtfT8="

// Channels — panel kanallari va zip ichidagi exe nomi.
var Channels = map[string]string{
	"admin-win":    "chust_admin.exe",
	"restoran-win": "chust_restaurant.exe",
}

var versionRe = regexp.MustCompile(`^\d+\.\d+\.\d+\+\d+$`)
var hexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Message — imzolanadigan baytlar:
//
//	ondex-panel-update/v1\n<kanal>\n<versiya>\n<sha256 hex>
//
// Kanal xabarda: admin zip'ining imzosi restoran kanalida ishlatilmaydi.
func Message(channel, version, sha256hex string) ([]byte, error) {
	if _, ok := Channels[channel]; !ok {
		return nil, fmt.Errorf("noma'lum panel kanali %q", channel)
	}
	if !versionRe.MatchString(version) {
		return nil, fmt.Errorf("versiya %q - X.Y.Z+N bo'lishi kerak", version)
	}
	if !hexRe.MatchString(strings.ToLower(sha256hex)) {
		return nil, fmt.Errorf("sha256 noto'g'ri")
	}
	return []byte("ondex-panel-update/v1\n" + channel + "\n" + version + "\n" + strings.ToLower(sha256hex)), nil
}

// Verify — imzo panellardagi ochiq kalit bilan to'g'rimi.
func Verify(channel, version, sha256hex, sigB64 string) bool {
	msg, err := Message(channel, version, sha256hex)
	if err != nil {
		return false
	}
	pub, err := base64.StdEncoding.DecodeString(PublicKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pub), msg, sig)
}
