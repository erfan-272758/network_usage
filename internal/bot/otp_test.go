package bot

import "testing"

func TestExtractOTP(t *testing.T) {
	for _, c := range []struct{ name, op, text, code, reason string }{
		{"bare", "irancell", "4821", "4821", ""},
		{"persian digits", "mci", "۴۸۲۱۵", "48215", ""},
		{"arabic digits", "mci", "٤٨٢١٥", "48215", ""},
		{"separated", "mci", "48 21-5", "48215", ""},
		{"short label", "mci", "کد: ۴۸۲۱۵", "48215", ""},
		{"spelled out", "mci", "کد 4 8 2 1 5", "48215", ""},
		{"whole sms", "mci", "همراه من\nکد ورود شما: ۴۸۲۱۵\nاین کد را در اختیار دیگران قرار ندهید.\nلغو۱۱", "48215", ""},
		{"web otp sms repeats the code", "mci", "کد ورود: 48215\n@my.mci.ir #48215", "48215", ""},
		{"sms with date", "irancell", "ایرانسل 1405/10/03 12:43 رمز یکبار مصرف 4821", "4821", ""},
		{"sms with phone", "irancell", "رمز ورود 09351234567: 4821", "4821", ""},
		{"sms with support line", "mci", "code 48215 تماس 021-12345678", "48215", ""},
		{"operator length wins", "mci", "پیگیری 991234 کد 48215", "48215", ""},
		{"keyword wins", "rightel", "پیگیری 991234 رمز شما 48215 است", "48215", ""},
		{"two codes", "mci", "کد 48215 یا کد 73920", "", otpAmbiguous},
		{"phone again", "mci", "09121234567", "", otpLooksLikePhone},
		{"too short", "mci", "482", "", otpNotFound},
		{"text only", "mci", "کد نیومد", "", otpNotFound},
		{"unrelated small numbers", "mci", "2 بار زدم 10 دقیقه 15 ثانیه", "", otpNotFound},
		{"empty", "mci", "", "", otpNotFound},
	} {
		if code, reason := extractOTP(c.op, c.text); code != c.code || reason != c.reason {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, code, reason, c.code, c.reason)
		}
	}
}
