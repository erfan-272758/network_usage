package bot

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/erfan-272758/network_usage/internal/units"
)

// Why no login code could be read from a message.
const (
	otpLooksLikePhone = "phone"
	otpAmbiguous      = "ambiguous"
	otpNotFound       = "not_found"
)

const (
	otpMinLen = 4
	otpMaxLen = 8
)

// otpLen is the code length seen in real logins; it only breaks ties.
var otpLen = map[string]int{"irancell": 4, "mci": 5}

var (
	digitRun = regexp.MustCompile(`[0-9]+`)
	// The first number after a word for "code", at most 25 characters later.
	otpKeyword = regexp.MustCompile(`(?i)(?:کد|رمز|code|otp|password)[^0-9]{0,25}?([0-9]+)`)
)

// extractOTP reads the login code from what the user sent: the bare code, the
// code with separators, or the operator's whole SMS. When it finds no single
// plausible code it returns "" and the reason.
func extractOTP(op, text string) (code, reason string) {
	t := units.ASCIIDigits(text)
	digits := strings.Join(digitRun.FindAllString(t, -1), "")
	if !strings.ContainsFunc(t, unicode.IsLetter) {
		switch {
		case otpSized(digits):
			return digits, ""
		case len(digits) >= 10 && len(digits) <= 14:
			return "", otpLooksLikePhone
		}
		return "", otpNotFound
	}

	var found []string
	for _, loc := range digitRun.FindAllStringIndex(t, -1) {
		if s := t[loc[0]:loc[1]]; otpSized(s) && !partOfDateOrNumber(t, loc[0], loc[1]) {
			found = appendNew(found, s)
		}
	}
	switch len(found) {
	case 0:
		// "کد 1 2 3 4 5": the digits only add up to a code together.
		if len(digitRun.FindAllString(t, -1)) == len(digits) && otpSized(digits) {
			return digits, ""
		}
		return "", otpNotFound
	case 1:
		return found[0], ""
	}
	var sized []string
	for _, s := range found {
		if len(s) == otpLen[op] {
			sized = append(sized, s)
		}
	}
	if len(sized) == 1 {
		return sized[0], ""
	}
	if len(sized) == 0 {
		sized = found
	}
	var named []string
	for _, m := range otpKeyword.FindAllStringSubmatch(t, -1) {
		for _, s := range sized {
			if m[1] == s {
				named = appendNew(named, s)
			}
		}
	}
	if len(named) == 1 {
		return named[0], ""
	}
	return "", otpAmbiguous
}

func otpSized(s string) bool { return len(s) >= otpMinLen && len(s) <= otpMaxLen }

func appendNew(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// partOfDateOrNumber reports whether t[i:j] is one piece of a date, a link or a
// longer number, such as 1405/10/03 or 021-12345678.
func partOfDateOrNumber(t string, i, j int) bool {
	digit := func(k int) bool { return k >= 0 && k < len(t) && t[k] >= '0' && t[k] <= '9' }
	if i > 0 && (t[i-1] == '/' || (strings.IndexByte("-.*", t[i-1]) >= 0 && digit(i-2))) {
		return true
	}
	return j < len(t) && (t[j] == '/' || (strings.IndexByte("-.*", t[j]) >= 0 && digit(j+1)))
}
