package users

// TopicUserDeleted — akkaunt butunlay o'chirildi (outbox hodisasi, kalit =
// foydalanuvchi ID). Boshqa modullar o'z jadvalidagi shu foydalanuvchiga
// tegishli SHAXSIY ma'lumotni o'zi tozalaydi (masalan catalog: sevimlilar).
//
// ADR-003: identity boshqa modul jadvaliga SQL yozmaydi - avval
// `DELETE FROM favorites` shu yerda edi.
const TopicUserDeleted = "identity.user_deleted"

// UserDeletedEvent — payload.
type UserDeletedEvent struct {
	UserID string `json:"user_id"`
}
