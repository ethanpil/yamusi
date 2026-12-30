package yxc

import (
	"errors"
	"fmt"
)

var (
	// ErrUnreachable means that the receiver gave no answer: it is off, disconnected, or too slow.
	ErrUnreachable = errors.New("the receiver doesn't answer")
	// ErrBadAnswer means that something answered, but not the way a MusicCast receiver does.
	ErrBadAnswer = errors.New("the receiver's answer makes no sense")
	// ErrUnknownZone means that the zone name isn't one that MusicCast has.
	ErrUnknownZone = errors.New("unknown zone")
)

// Code is the response_code of an answer. 0 is success and never becomes an error.
type Code int

// Response codes.
const (
	CodeInitializing     Code = 1
	CodeInternalError    Code = 2
	CodeInvalidRequest   Code = 3
	CodeInvalidParameter Code = 4
	CodeGuarded          Code = 5
	CodeTimeout          Code = 6
	CodeUpdating         Code = 99
	CodeAccessError      Code = 100
	CodeAccessDenied     Code = 112
	CodeLinking          Code = 200
	CodeUnlinking        Code = 201
)

var codeMeanings = map[Code]string{
	CodeInitializing:     "the receiver is starting up",
	CodeInternalError:    "the receiver had an internal error",
	CodeInvalidRequest:   "the receiver doesn't support this",
	CodeInvalidParameter: "the receiver doesn't accept this value",
	CodeGuarded:          "the receiver can't do this right now",
	CodeTimeout:          "the receiver took too long",
	CodeUpdating:         "the receiver is updating its firmware",
	CodeAccessError:      "the receiver can't reach the music source",
	101:                  "the music service reported an error",
	102:                  "the music service doesn't know the user name",
	103:                  "the music service rejected the password",
	104:                  "the music service account has expired",
	105:                  "the music service account is disconnected",
	106:                  "no more music service accounts can be added",
	107:                  "the music service is down for maintenance",
	108:                  "the music service rejected the account",
	109:                  "the music service reported a license error",
	110:                  "the music service allows no changes right now",
	111:                  "no more stations can be added",
	CodeAccessDenied:     "the music source denied access",
	113:                  "a playlist must be chosen first",
	114:                  "a playlist must be created first",
	115:                  "the music service is used on too many devices",
	CodeLinking:          "the receiver is still linking",
	CodeUnlinking:        "the receiver is still unlinking",
}

// String says in plain words what the code means.
func (c Code) String() string {
	if meaning, ok := codeMeanings[c]; ok {
		return meaning
	}
	return "the receiver reported an unknown problem"
}

// Temporary reports whether the same request can succeed a little later.
func (c Code) Temporary() bool {
	switch c {
	case CodeInitializing, CodeGuarded, CodeTimeout, CodeLinking, CodeUnlinking:
		return true
	default:
		return false
	}
}

// CodeError is an answer in which the receiver refuses a request.
type CodeError struct {
	Code Code
}

// Error implements error.
func (e *CodeError) Error() string {
	return fmt.Sprintf("%s (code %d)", e.Code, int(e.Code))
}

// ErrorCode returns the response code behind err, or 0 if the receiver didn't refuse.
func ErrorCode(err error) Code {
	var refused *CodeError
	if errors.As(err, &refused) {
		return refused.Code
	}
	return 0
}
