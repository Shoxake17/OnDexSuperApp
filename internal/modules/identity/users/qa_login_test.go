package users

import (
	"context"
	"testing"
	"time"
)

const qaPhone = "+998770000001"

func qaService(t *testing.T, role Role, deleted bool) *Service {
	t.Helper()
	sms := &countingSms{}
	s := newServiceWithSms(sms).WithoutSms()
	repo := s.users.(*fakeUserRepo)
	if role != "" {
		u := &User{ID: "qa-user", Phone: qaPhone, Role: role, PhoneVerified: true, CreatedAt: time.Now()}
		if deleted {
			now := time.Now()
			u.DeletedAt = &now
		}
		_ = repo.Create(context.Background(), u)
	}
	s, err := s.WithQALogin([]string{qaPhone})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Asosiy oqim: kod SMS'siz yaratiladi, qutidan BIR MARTA olinadi va
// oddiy Verify bilan ishlaydi.
func TestQALoginCodeGoesToInbox(t *testing.T) {
	for _, role := range []Role{RoleCustomer, RoleCourier, RoleWaiter} {
		t.Run(string(role), func(t *testing.T) {
			s := qaService(t, role, false)
			ctx := context.Background()
			if _, _, err := s.RequestCode(ctx, "+998 77 000-00-01"); err != nil {
				t.Fatalf("QA kodi berilishi kerak edi: %v", err)
			}
			code, ok := s.TakeQACode(qaPhone)
			if !ok || len(code) != 6 {
				t.Fatalf("qutida kod yo'q: %q %v", code, ok)
			}
			if _, again := s.TakeQACode(qaPhone); again {
				t.Fatal("kod qutidan ikkinchi marta olinmasligi kerak")
			}
			if _, _, err := s.Verify(ctx, qaPhone, code); err != nil {
				t.Fatalf("Verify: %v", err)
			}
		})
	}
}

// Begona restoran egasi va o'chirilgan akkaunt QA kodi bilan OCHILMAYDI.
func TestQALoginRejectsPrivilegedAndDeleted(t *testing.T) {
	for _, c := range []struct {
		name    string
		role    Role
		deleted bool
	}{
		{"restoran", RoleRestaurant, false},
		{"do'kon", RoleStore, false},
		{"o'chirilgan", RoleCourier, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := qaService(t, c.role, c.deleted)
			ctx := context.Background()
			if s.QALoginActive(ctx, qaPhone) {
				t.Fatal("QA kirishi faol bo'lmasligi kerak")
			}
			_, _, _ = s.RequestCode(ctx, qaPhone)
			if _, ok := s.TakeQACode(qaPhone); ok {
				t.Fatal("qutiga kod tushmasligi kerak")
			}
		})
	}
}

// ONDEXECOSY-521: akkauntsiz QA raqami — mijoz sifatida ro'yxatdan o'tadi.
func TestQALoginSignupNewCustomer(t *testing.T) {
	s := qaService(t, "", false)
	ctx := context.Background()
	if _, _, err := s.RequestCode(ctx, qaPhone); err != nil {
		t.Fatal(err)
	}
	code, ok := s.TakeQACode(qaPhone)
	if !ok {
		t.Fatal("yangi QA raqamining kodi qutiga tushishi kerak")
	}
	_, u, err := s.Verify(ctx, qaPhone, code)
	if err != nil || u.Role != RoleCustomer {
		t.Fatalf("mijoz ochilishi kerak edi: %+v %v", u, err)
	}
}

// ONDEXECOSY-521: restoran egasi FAQAT biznesi QA_RESTAURANTS'da bo'lsa.
func TestQALoginTestRestaurantOwner(t *testing.T) {
	sms := &countingSms{}
	s := newServiceWithSms(sms).WithoutSms()
	repo := s.users.(*fakeUserRepo)
	_ = repo.Create(context.Background(), &User{ID: "qa-owner", Phone: qaPhone, Role: RoleRestaurant,
		EntityID: "rest-qa", PhoneVerified: true, CreatedAt: time.Now()})
	s, err := s.WithQALogin([]string{qaPhone})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if s.QALoginActive(ctx, qaPhone) {
		t.Fatal("QA biznesi berilmagan — egasi ochilmasligi kerak")
	}
	s.WithQABusinesses([]string{"rest-other"})
	if s.QALoginActive(ctx, qaPhone) {
		t.Fatal("begona biznes — egasi ochilmasligi kerak")
	}
	s.WithQABusinesses([]string{"rest-qa"})
	if !s.QALoginActive(ctx, qaPhone) {
		t.Fatal("test restoran egasi QA kodi bilan kirishi kerak")
	}
}

// Muddati o'tgan kod qutidan berilmaydi.
func TestQALoginCodeExpires(t *testing.T) {
	s := qaService(t, RoleCourier, false)
	if _, _, err := s.RequestCode(context.Background(), qaPhone); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Now().Add(codeTTL + time.Second) }
	if _, ok := s.TakeQACode(qaPhone); ok {
		t.Fatal("muddati o'tgan kod berilmasligi kerak")
	}
}

// O'chiq holat (standart) va TEST_OTP bilan to'qnashuv.
func TestQALoginDisabledAndOverlap(t *testing.T) {
	s := newServiceWithSms(&countingSms{})
	if s.QALoginActive(context.Background(), qaPhone) {
		t.Fatal("QA_PHONES bo'sh — o'chiq bo'lishi kerak")
	}
	if _, ok := s.TakeQACode(qaPhone); ok {
		t.Fatal("o'chiq holatda quti yo'q")
	}
	if _, err := s.WithQALogin(nil); err == nil {
		t.Fatal("bo'sh ro'yxat rad etilishi kerak")
	}
	withTest, err := newServiceWithSms(&countingSms{}).WithTestLogin(TestLogins, TestLoginCode)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withTest.WithQALogin([]string{goPhone}); err == nil {
		t.Fatal("TEST_OTP raqami QA ro'yxatiga qo'shilmasligi kerak")
	}
}

// ONDEXECOSY-510: QA admin kodni qutidan oladi (birinchi omil; parol+TOTP
// va faqat-o'qish serverda alohida).
func TestQALoginAdminGetsCode(t *testing.T) {
	s := qaService(t, RoleAdmin, false)
	if _, _, err := s.RequestCode(context.Background(), qaPhone); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.TakeQACode(qaPhone); !ok {
		t.Fatal("QA admin kodi qutiga tushishi kerak")
	}
}
