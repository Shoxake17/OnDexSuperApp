// Package panelupdate — Windows panel (FF-5, ONDEXECOSY-547) va mobil ilova
// (ONDEXECOSY-663) yangilanishlarining imzosi. Bitta joyda: imzolovchi
// (`cmd/panelsign`), joylovchi (`cmd/r2upload -panel-release` /
// `-android-release`) va ilovaning o'zi (`panel_updater.dart`,
// `ondex_core/lib/src/app_update/app_updater.dart`) AYNAN shu xabar
// shaklini ishlatadi.
package panelupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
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

// APKChannels — saytdagi Android relizlari (`cmd/r2upload` kanallari).
// Ilova ichidan yangilanadi: APK imzosi tekshirilmasa o'rnatilmaydi.
var APKChannels = map[string]bool{
	"android":  true,
	"ondexgo":  true,
	"ondexpro": true,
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
	return verifyMsg(msg, sigB64)
}

func verifyMsg(msg []byte, sigB64 string) bool {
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

// AppMessage — mobil ilova APK relizining imzolanadigan baytlari:
//
//	ondex-app-update/v1\n<kanal>\n<versiya>\n<sha256 hex>\n<min_build>
//
// `min_build` ham imzoda: R2/CDN buzilsa ham hujumchi barcha ilovalarni
// "majburiy yangilash" ekraniga qamab qo'ya olmaydi. Prefiks paneldagidan
// boshqa - panel imzosi APK uchun ishlatilmaydi (va aksincha).
func AppMessage(channel, version, sha256hex string, minBuild int) ([]byte, error) {
	if !APKChannels[channel] {
		return nil, fmt.Errorf("noma'lum ilova kanali %q", channel)
	}
	if !versionRe.MatchString(version) {
		return nil, fmt.Errorf("versiya %q - X.Y.Z+N bo'lishi kerak", version)
	}
	if !hexRe.MatchString(strings.ToLower(sha256hex)) {
		return nil, fmt.Errorf("sha256 noto'g'ri")
	}
	build, _ := strconv.Atoi(version[strings.IndexByte(version, '+')+1:])
	if minBuild < 0 || minBuild > build {
		return nil, fmt.Errorf("min_build %d - 0..%d oralig'ida bo'lishi kerak", minBuild, build)
	}
	return []byte(fmt.Sprintf("ondex-app-update/v1\n%s\n%s\n%s\n%d", channel, version, strings.ToLower(sha256hex), minBuild)), nil
}

// VerifyApp — APK relizi imzosi ochiq kalit bilan to'g'rimi.
func VerifyApp(channel, version, sha256hex string, minBuild int, sigB64 string) bool {
	msg, err := AppMessage(channel, version, sha256hex, minBuild)
	if err != nil {
		return false
	}
	return verifyMsg(msg, sigB64)
}
