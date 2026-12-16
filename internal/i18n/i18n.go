// Package i18n gives user-facing text in the chosen language.
//
// The Vietnamese text in the code is the key, so the code stays readable and a
// missing translation falls back to Vietnamese. en.go holds the English text;
// i18n_test.go fails when a text is not wrapped or not translated.
package i18n

import (
	"fmt"
	"sync/atomic"
)

const (
	Vietnamese = "vi"
	English    = "en"
)

var english atomic.Bool

// Set picks the language for all text from now on. Anything but "en" is Vietnamese.
func Set(lang string) { english.Store(lang == English) }

// Lang is the current language.
func Lang() string {
	if english.Load() {
		return English
	}
	return Vietnamese
}

// T translates text, then fills in args as fmt.Sprintf does. English texts may
// take the args in another order with %[2]s.
func T(text string, args ...any) string {
	if english.Load() {
		if e, ok := en[text]; ok {
			text = e
		}
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// Error is an error whose text follows the language at the time it is shown, so
// it can be a package variable.
func Error(text string, args ...any) error { return &message{text, args} }

type message struct {
	text string
	args []any
}

func (m *message) Error() string { return T(m.text, m.args...) }
