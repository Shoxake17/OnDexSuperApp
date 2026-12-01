package notify

import "strings"

// ┌─ FCM MANZILI: ESKI TOKEN YOKI FID (ONDEXECOSY-566) ───────────────┐
// Firebase registration token'dan Firebase Installation ID (FID) ga
// o'tmoqda: FCM v1 `message.token` eskirgan, o'rniga `message.fid`
// (https://firebase.google.com/docs/reference/fcm/rest/v1/projects.messages).
// O'chirish sanasi e'lon qilinmagan, ikkalasi hozir to'liq ishlaydi.
//
// Ilovaning yangi versiyalari FID, eskilari token yuboradi - ikkalasi
// ham `device_tokens.token` da turadi. FID `fid:` prefiksi bilan
// saqlanadi, shuning uchun:
//   - jadval, interfeys va o'lik manzilni o'chirish o'zgarmaydi
//     (`PushDetailed` qaytargan satr aynan bazadagi qiymat);
//   - FID va token hech qachon to'qnashmaydi (PRIMARY KEY);
//   - yuborishda prefiksga qarab to'g'ri maydon tanlanadi.
// └───────────────────────────────────────────────────────────────────┘

// FIDPrefix — bazada FID manzilining belgisi.
const FIDPrefix = "fid:"

// FIDTarget — FID'ni bazada saqlanadigan ko'rinishga keltiradi.
func FIDTarget(fid string) string { return FIDPrefix + fid }

// IsFIDTarget — saqlangan manzil FID'mi (eski token emas).
func IsFIDTarget(target string) bool { return strings.HasPrefix(target, FIDPrefix) }

// fcmTarget — FCM v1 `message` dagi maydon nomi va qiymati.
func fcmTarget(target string) (field, value string) {
	if IsFIDTarget(target) {
		return "fid", strings.TrimPrefix(target, FIDPrefix)
	}
	return "token", target
}
