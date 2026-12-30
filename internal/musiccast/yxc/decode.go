package yxc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// decodeAnswer checks response_code and reads the rest of an answer into out, unless out is nil.
func decodeAnswer(data []byte, out any) error {
	var status struct {
		Code *int `json:"response_code"`
	}
	if err := decode(data, &status); err != nil {
		return err
	}
	if status.Code == nil {
		return fmt.Errorf("%w: no response_code", ErrBadAnswer)
	}
	if *status.Code != 0 {
		return &CodeError{Code: Code(*status.Code)}
	}
	if out == nil {
		return nil
	}
	return decode(data, out)
}

// decode reads JSON the way receivers write it, which isn't always the way they document it. A
// field of an unexpected type keeps its zero value instead of spoiling everything around it.
func decode(data []byte, out any) error {
	data = clean(data)
	if jsontext.Value(data).Kind() != '{' {
		return fmt.Errorf("%w: not a JSON object", ErrBadAnswer)
	}
	err := json.Unmarshal(data, out,
		jsontext.AllowDuplicateNames(true),
		// clean repairs broken UTF-8, but half of an escaped character pair is left.
		jsontext.AllowInvalidUTF8(true),
		json.WithUnmarshalers(json.UnmarshalFromFunc(decodeLoosely)))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadAnswer, err)
	}
	return nil
}

// clean repairs text that receivers pass on unchecked from tags and stations: cut-off UTF-8, and
// control characters, which JSON allows only escaped. It also drops a byte order mark. It returns a
// copy.
func clean(data []byte) []byte {
	data = bytes.TrimPrefix(bytes.ToValidUTF8(data, []byte("\uFFFD")), []byte("\uFEFF"))
	for i, b := range data {
		if b < ' ' {
			data[i] = ' '
		}
	}
	return bytes.TrimSpace(data)
}

// decodeLoosely accepts numbers and booleans written as text and the other way around, and skips
// values that don't fit at all.
func decodeLoosely(dec *jsontext.Decoder, target any) error {
	v := reflect.ValueOf(target).Elem()
	base := v.Type()
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	switch base.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Float64:
		value, err := dec.ReadValue()
		if err != nil {
			return err
		}
		if text, ok := scalarText(value); ok {
			setScalar(v, text)
		}
		return nil
	case reflect.Struct, reflect.Map:
		return skipUnless(dec, '{')
	case reflect.Slice:
		return skipUnless(dec, '[')
	default:
		return errors.ErrUnsupported
	}
}

// skipUnless leaves a value of the wanted kind to the normal rules, and passes over any other.
func skipUnless(dec *jsontext.Decoder, want jsontext.Kind) error {
	if dec.PeekKind() == want {
		return errors.ErrUnsupported
	}
	return dec.SkipValue()
}

// scalarText returns a string, number, or boolean as text. It returns false for anything else.
func scalarText(value jsontext.Value) (string, bool) {
	switch value.Kind() {
	case '"':
		var s string
		err := json.Unmarshal(value, &s, jsontext.AllowInvalidUTF8(true))
		return s, err == nil
	case '0', 't', 'f':
		return string(value), true
	default:
		return "", false
	}
}

// setScalar writes text into a string, number, or boolean, or into a new one that a pointer gets.
// It changes nothing and returns false if the text doesn't fit.
func setScalar(v reflect.Value, text string) bool {
	switch v.Kind() {
	case reflect.Pointer:
		fresh := reflect.New(v.Type().Elem())
		if !setScalar(fresh.Elem(), text) {
			return false
		}
		v.Set(fresh)
	case reflect.String:
		v.SetString(text)
	case reflect.Bool:
		on, ok := parseSwitch(text)
		if !ok {
			return false
		}
		v.SetBool(on)
	default:
		return setNumber(v, text)
	}
	return true
}

func parseSwitch(text string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "on", "1":
		return true, true
	case "false", "off", "0":
		return false, true
	default:
		return false, false
	}
}

func setNumber(v reflect.Value, text string) bool {
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	// NaN fails the comparison too. The largest integers are attributes, which use all of 32 bits
	// without a sign.
	if err != nil || !(math.Abs(f) <= math.MaxUint32) {
		return false
	}
	if v.Kind() == reflect.Float64 {
		v.SetFloat(f)
	} else {
		v.SetInt(int64(math.Round(f)))
	}
	return true
}
