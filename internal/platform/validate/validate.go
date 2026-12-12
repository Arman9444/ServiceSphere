// Package validate collects field-level validation errors in a readable way:
//
//	v := validate.New()
//	v.Required("email", in.Email)
//	v.Email("email", in.Email)
//	v.Len("full_name", in.FullName, 1, 120)
//	if err := v.Err(); err != nil { return err }
package validate

import (
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
)

type Validator struct {
	fields map[string]string
}

func New() *Validator { return &Validator{fields: map[string]string{}} }

// Check records msg for field when ok is false (first error per field wins).
func (v *Validator) Check(ok bool, field, msg string) {
	if !ok {
		if _, exists := v.fields[field]; !exists {
			v.fields[field] = msg
		}
	}
}

func (v *Validator) Required(field, value string) {
	v.Check(strings.TrimSpace(value) != "", field, "is required")
}

func (v *Validator) Len(field, value string, min, max int) {
	n := utf8.RuneCountInString(strings.TrimSpace(value))
	v.Check(n >= min && n <= max, field, lenMsg(min, max))
}

func (v *Validator) MaxLen(field, value string, max int) {
	v.Check(utf8.RuneCountInString(value) <= max, field, "must be at most "+itoa(max)+" characters")
}

func (v *Validator) Email(field, value string) {
	addr, err := mail.ParseAddress(value)
	v.Check(err == nil && addr.Address == value && strings.Contains(value, "."), field, "must be a valid email address")
}

var phoneRe = regexp.MustCompile(`^\+?[0-9][0-9 \-]{6,18}$`)

func (v *Validator) Phone(field, value string) {
	if value == "" {
		return
	}
	v.Check(phoneRe.MatchString(value), field, "must be a valid phone number")
}

// Password enforces a length-first policy (NIST 800-63B): 10–128 chars, not all one class.
func (v *Validator) Password(field, value string) {
	n := utf8.RuneCountInString(value)
	if n < 10 || n > 128 {
		v.Check(false, field, "must be between 10 and 128 characters")
		return
	}
	var letter, digitOrSymbol bool
	for _, r := range value {
		switch {
		case unicode.IsLetter(r):
			letter = true
		default:
			digitOrSymbol = true
		}
	}
	v.Check(letter && digitOrSymbol, field, "must contain letters and at least one number or symbol")
}

func (v *Validator) OneOf(field, value string, allowed ...string) {
	for _, a := range allowed {
		if value == a {
			return
		}
	}
	v.Check(false, field, "must be one of: "+strings.Join(allowed, ", "))
}

func (v *Validator) Range(field string, value, min, max int64) {
	v.Check(value >= min && value <= max, field, "must be between "+itoa64(min)+" and "+itoa64(max))
}

func (v *Validator) Future(field string, t time.Time, now time.Time) {
	v.Check(t.After(now), field, "must be in the future")
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (v *Validator) Slug(field, value string) {
	v.Check(slugRe.MatchString(value), field, "must contain lowercase letters, numbers and hyphens")
}

func (v *Validator) Valid() bool { return len(v.fields) == 0 }

// Err returns an apperr validation error, or nil when there are no failures.
func (v *Validator) Err() error {
	if v.Valid() {
		return nil
	}
	return apperr.Validation(v.fields)
}

func lenMsg(min, max int) string {
	if min <= 1 {
		return "must be between 1 and " + itoa(max) + " characters"
	}
	return "must be between " + itoa(min) + " and " + itoa(max) + " characters"
}

func itoa(n int) string { return itoa64(int64(n)) }

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Slugify converts a title into a URL slug ("AC Repair & Gas" -> "ac-repair-gas").
func Slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 60 {
		out = strings.TrimRight(out[:60], "-")
	}
	if out == "" {
		out = "item"
	}
	return out
}
