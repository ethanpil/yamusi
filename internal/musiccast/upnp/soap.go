package upnp

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// ActionError means that the receiver understood a request and refused it.
type ActionError struct {
	Code ActionCode
	// Description is the receiver's own explanation. It can be empty or misleading.
	Description string
}

// ActionCode is a UPnP error code.
type ActionCode int

// Action codes that callers may want to handle.
const (
	CodeInvalidAction          ActionCode = 401
	CodeInvalidArgs            ActionCode = 402
	CodeActionFailed           ActionCode = 501
	CodeTransitionNotAvailable ActionCode = 701
	CodeFormatNotSupported     ActionCode = 704
	CodeTransportLocked        ActionCode = 705
	CodeSeekModeNotSupported   ActionCode = 710
	CodeIllegalSeekTarget      ActionCode = 711
	CodeIllegalMIMEType        ActionCode = 714
	CodeContentBusy            ActionCode = 715
	CodeResourceNotFound       ActionCode = 716
	CodePlaySpeedNotSupported  ActionCode = 717
	CodeInvalidInstance        ActionCode = 718
)

var actionMeanings = map[ActionCode]string{
	CodeInvalidAction:          "the receiver doesn't support this",
	602:                        "the receiver doesn't support this",
	CodeInvalidArgs:            "the receiver doesn't accept this value",
	CodeActionFailed:           "the receiver couldn't do this",
	CodeTransitionNotAvailable: "the receiver can't do this right now",
	702:                        "the music is empty",
	703:                        "the receiver couldn't read the music",
	CodeFormatNotSupported:     "the receiver can't play this format",
	CodeTransportLocked:        "the receiver is locked by another app",
	CodeSeekModeNotSupported:   "the receiver can't change the position",
	CodeIllegalSeekTarget:      "the music doesn't have this position",
	CodeIllegalMIMEType:        "the receiver can't play this format",
	CodeContentBusy:            "the music is in use",
	CodeResourceNotFound:       "the receiver can't find the music",
	CodePlaySpeedNotSupported:  "the receiver doesn't support this speed",
	CodeInvalidInstance:        "the receiver has no such player",
}

// String says in plain words what the code means.
func (c ActionCode) String() string {
	if meaning, ok := actionMeanings[c]; ok {
		return meaning
	}
	return "the receiver reported an unknown problem"
}

func (e *ActionError) Error() string {
	out := e.Code.String() + " (UPnP error " + strconv.Itoa(int(e.Code))
	if e.Description != "" {
		out += ": " + e.Description
	}
	return out + ")"
}

// ErrorCode returns the code with which the receiver refused a request, or 0 if it didn't.
func ErrorCode(err error) ActionCode {
	if refused, ok := errors.AsType[*ActionError](err); ok {
		return refused.Code
	}
	return 0
}

// action is one request to a UPnP service.
type action struct {
	name string
	// args are sent in this order, which the standard requires.
	args []argument
	// slow gives the receiver more time.
	slow bool
}

type argument struct{ name, value string }

// envelope writes the request body. Every AVTransport action starts with the player's number, which
// is always 0.
func (a action) envelope(serviceType string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"` +
		` s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>` +
		`<u:` + a.name + ` xmlns:u="` + escape(serviceType) + `"><InstanceID>0</InstanceID>`)
	for _, arg := range a.args {
		b.WriteString(element(arg.name, arg.value))
	}
	b.WriteString(`</u:` + a.name + `></s:Body></s:Envelope>`)
	return b.String()
}

// envelopeXML is an answer. Names match in any namespace.
type envelopeXML struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		Fault *struct {
			Code        int    `xml:"detail>UPnPError>errorCode"`
			Description string `xml:"detail>UPnPError>errorDescription"`
		} `xml:"Fault"`
		Answer struct {
			Values []struct {
				XMLName xml.Name
				Text    string `xml:",chardata"`
			} `xml:",any"`
		} `xml:",any"`
	} `xml:"Body"`
}

// parseAnswer returns the values of an answer by name, or the receiver's refusal.
func parseAnswer(status int, data []byte) (map[string]string, error) {
	envelope, err := parseEnvelope(data)
	switch {
	case err == nil && envelope.Body.Fault != nil:
		fault := envelope.Body.Fault
		return nil, &ActionError{
			Code:        ActionCode(fault.Code),
			Description: strings.TrimSpace(fault.Description),
		}
	case status != http.StatusOK:
		return nil, fmt.Errorf("%w: HTTP status %d", yxc.ErrBadAnswer, status)
	case errors.Is(err, errNoXML):
		// Some players confirm a command with the status alone.
		return map[string]string{}, nil
	case err != nil:
		return nil, fmt.Errorf("%w: %w", yxc.ErrBadAnswer, err)
	}
	values := map[string]string{}
	for _, v := range envelope.Body.Answer.Values {
		values[v.XMLName.Local] = strings.TrimSpace(v.Text)
	}
	return values, nil
}

func parseEnvelope(data []byte) (*envelopeXML, error) {
	data, err := cleanXML(data)
	if err != nil {
		return nil, err
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = anyCharset
	var envelope envelopeXML
	if err := decoder.Decode(&envelope); err != nil {
		return nil, err
	}
	return &envelope, nil
}
