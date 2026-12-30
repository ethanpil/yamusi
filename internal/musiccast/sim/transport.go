package sim

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const transportService = "urn:schemas-upnp-org:service:AVTransport:1"

// upnpError is an error code of UPnP or AVTransport.
type upnpError int

const (
	upnpOK                upnpError = 0
	upnpInvalidAction     upnpError = 401
	upnpInvalidArgs       upnpError = 402
	upnpActionFailed      upnpError = 501
	upnpWrongTransition   upnpError = 701
	upnpUnknownSeekMode   upnpError = 710
	upnpIllegalSeekTarget upnpError = 711
	upnpUnknownSpeed      upnpError = 717
	upnpUnknownInstance   upnpError = 718
)

var upnpErrorTexts = map[upnpError]string{
	upnpInvalidAction:     "Invalid Action",
	upnpInvalidArgs:       "Invalid Args",
	upnpActionFailed:      "Action Failed",
	upnpWrongTransition:   "Transition not available",
	upnpUnknownSeekMode:   "Seek mode not supported",
	upnpIllegalSeekTarget: "Illegal seek target",
	upnpUnknownSpeed:      "Play speed not supported",
	upnpUnknownInstance:   "Invalid InstanceID",
}

// transport is what controllers pushed. The player decides whether it plays.
type transport struct {
	media, next *item
}

// soapCall is a request to the AVTransport service.
type soapCall struct {
	action string
	args   map[string]string
	// fromApp is true when the request looks like one of a MusicCast app.
	fromApp bool
}

// output is a list of names and values, because the order counts in SOAP.
type output [][2]string

type transportAction func(*Receiver, soapCall) (output, upnpError)

var transportActions = map[string]transportAction{
	"SetAVTransportURI":     (*Receiver).setTransportURI,
	"SetNextAVTransportURI": (*Receiver).setNextTransportURI,
	"Play":                  (*Receiver).transportPlay,
	"Stop":                  (*Receiver).transportStop,
	"Pause":                 (*Receiver).transportPause,
	"Seek":                  (*Receiver).transportSeek,
	"GetTransportInfo":      (*Receiver).transportInfo,
	"GetPositionInfo":       (*Receiver).positionInfo,
	"GetMediaInfo":          (*Receiver).mediaInfo,
}

func (r *Receiver) handleTransport(w http.ResponseWriter, req *http.Request, body []byte) {
	if req.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	call, err := readSOAP(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	call.fromApp = strings.HasPrefix(req.UserAgent(), "MusicCast/")
	var out output
	var problem upnpError
	r.do(func() {
		out, problem = r.runTransport(call, req.Header.Get("SOAPACTION"))
		r.logCall(Call{Endpoint: "AVTransport/" + call.action, Body: string(body),
			UserAgent: req.UserAgent(), Code: int(problem)})
	})
	writeSOAP(w, call.action, out, problem)
}

func (r *Receiver) runTransport(call soapCall, header string) (output, upnpError) {
	run, ok := transportActions[call.action]
	switch {
	case !ok || header != `"`+transportService+"#"+call.action+`"`:
		return nil, upnpInvalidAction
	case call.args["InstanceID"] != "0":
		return nil, upnpUnknownInstance
	case r.refused("AVTransport/"+call.action) != codeOK:
		return nil, upnpActionFailed
	default:
		return run(r, call)
	}
}

// readSOAP finds the action and its arguments.
func readSOAP(body []byte) (soapCall, error) {
	var envelope struct {
		XMLName xml.Name `xml:"http://schemas.xmlsoap.org/soap/envelope/ Envelope"`
		Body    struct {
			Action struct {
				XMLName xml.Name
				Args    []struct {
					XMLName xml.Name
					Value   string `xml:",chardata"`
				} `xml:",any"`
			} `xml:",any"`
		} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Body"`
	}
	if err := xml.Unmarshal(body, &envelope); err != nil {
		return soapCall{}, fmt.Errorf("read the SOAP request: %w", err)
	}
	action := envelope.Body.Action
	if action.XMLName.Space != transportService {
		return soapCall{}, fmt.Errorf("the service is %q, not AVTransport", action.XMLName.Space)
	}
	call := soapCall{action: action.XMLName.Local, args: map[string]string{}}
	for _, arg := range action.Args {
		call.args[arg.XMLName.Local] = arg.Value
	}
	return call, nil
}

func writeSOAP(w http.ResponseWriter, action string, out output, problem upnpError) {
	var inner string
	if problem == upnpOK {
		inner = fmt.Sprintf(`<u:%sResponse xmlns:u="%s">%s</u:%[1]sResponse>`, action, transportService, out.xml())
	} else {
		inner = fmt.Sprintf(`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring>`+
			`<detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode>`+
			`<errorDescription>%s</errorDescription></UPnPError></detail></s:Fault>`, problem, upnpErrorTexts[problem])
	}
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	if problem != upnpOK {
		w.WriteHeader(http.StatusInternalServerError)
	}
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" `+
		`s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`+inner+`</s:Body></s:Envelope>`)
}

func (o output) xml() string {
	var b strings.Builder
	for _, field := range o {
		fmt.Fprintf(&b, "<%s>%s</%[1]s>", field[0], escapeXML(field[1]))
	}
	return b.String()
}

func escapeXML(text string) string {
	var b bytes.Buffer
	// Writing to memory can't fail.
	_ = xml.EscapeText(&b, []byte(text))
	return b.String()
}

// pushing reports whether the player is busy with what a controller pushed.
func (r *Receiver) pushing() bool {
	return r.transport.media != nil && r.player.item == r.transport.media && r.player.status != stopped
}

func (r *Receiver) setTransportURI(call soapCall) (output, upnpError) {
	if r.pushing() {
		r.stopPlayer()
	}
	uri := call.args["CurrentURI"]
	if uri == "" {
		r.transport = transport{}
		return nil, upnpOK
	}
	media, err := newPushedItem(uri, call.args["CurrentURIMetaData"])
	if err != nil {
		return nil, upnpInvalidArgs
	}
	r.transport = transport{media: media}
	return nil, upnpOK
}

func (r *Receiver) setNextTransportURI(call soapCall) (output, upnpError) {
	if r.transport.media == nil {
		return nil, upnpWrongTransition
	}
	uri := call.args["NextURI"]
	if uri == "" {
		r.transport.next = nil
		return nil, upnpOK
	}
	next, err := newPushedItem(uri, call.args["NextURIMetaData"])
	if err != nil {
		return nil, upnpInvalidArgs
	}
	r.transport.next = next
	return nil, upnpOK
}

// transportPlay needs a zone that is on and has the server input. Real receivers may accept the
// request without one, and then play nothing.
func (r *Receiver) transportPlay(call soapCall) (output, upnpError) {
	if speed := call.args["Speed"]; speed != "1" {
		return nil, upnpUnknownSpeed
	}
	if r.transport.media == nil {
		return nil, upnpWrongTransition
	}
	if !call.fromApp {
		// aiomusiccast found that receivers switch Main when another kind of program pushes music.
		r.selectInput(r.mainZone(), yxc.InputServer, false)
	}
	if r.player.input != yxc.InputServer || !r.heardAnywhere() {
		return nil, upnpWrongTransition
	}
	switch {
	case r.pushing() && r.player.status == paused:
		r.resume()
	case r.pushing() || take(&r.quirks.IgnorePlay):
	default:
		r.start(r.transport.media, 0)
	}
	return nil, upnpOK
}

func (r *Receiver) transportStop(soapCall) (output, upnpError) {
	if r.pushing() {
		r.stopPlayer()
	}
	return nil, upnpOK
}

func (r *Receiver) transportPause(soapCall) (output, upnpError) {
	if !r.pushing() || !r.canPause() {
		return nil, upnpWrongTransition
	}
	r.pausePlayer()
	return nil, upnpOK
}

// transportSeek starts the media again in the middle, for which the server must support it.
func (r *Receiver) transportSeek(call soapCall) (output, upnpError) {
	if call.args["Unit"] != "REL_TIME" {
		return nil, upnpUnknownSeekMode
	}
	if !r.pushing() || r.player.status == loading {
		return nil, upnpWrongTransition
	}
	it := r.player.item
	if !it.ranges || it.size == 0 || it.duration == 0 {
		return nil, upnpUnknownSeekMode
	}
	at, err := parseClock(call.args["Target"])
	if err != nil || at >= it.duration {
		return nil, upnpIllegalSeekTarget
	}
	if !r.quirks.IgnoreSeek {
		r.start(it, at)
	}
	return nil, upnpOK
}

// finishPushed goes to the next item that the controller sent, if there is one.
func (r *Receiver) finishPushed() {
	next := r.transport.next
	r.transport.next = nil
	if next == nil || take(&r.quirks.DropNext) {
		r.stopPlayer()
		return
	}
	r.transport.media = next
	r.start(next, 0)
}

func (r *Receiver) transportState() string {
	if r.transport.media == nil {
		return "NO_MEDIA_PRESENT"
	}
	if !r.pushing() {
		return "STOPPED"
	}
	switch r.player.status {
	case loading:
		return "TRANSITIONING"
	case paused:
		return "PAUSED_PLAYBACK"
	default:
		return "PLAYING"
	}
}

func (r *Receiver) transportInfo(soapCall) (output, upnpError) {
	return output{
		{"CurrentTransportState", r.transportState()},
		{"CurrentTransportStatus", "OK"},
		{"CurrentSpeed", "1"},
	}, upnpOK
}

// loaded returns the pushed media, or an empty item.
func (r *Receiver) loaded() item {
	if r.transport.media == nil {
		return item{}
	}
	return *r.transport.media
}

func (r *Receiver) positionInfo(soapCall) (output, upnpError) {
	media, position, track := r.loaded(), time.Duration(0), "0"
	if r.pushing() {
		position = r.position()
	}
	if r.transport.media != nil {
		track = "1"
	}
	return output{
		{"Track", track},
		{"TrackDuration", formatClock(media.duration)},
		{"TrackMetaData", media.meta},
		{"TrackURI", media.uri},
		{"RelTime", formatClock(position)},
		{"AbsTime", formatClock(position)},
		{"RelCount", "2147483647"},
		{"AbsCount", "2147483647"},
	}, upnpOK
}

func (r *Receiver) mediaInfo(soapCall) (output, upnpError) {
	media, tracks := r.loaded(), "0"
	if r.transport.media != nil {
		tracks = "1"
	}
	next := item{}
	if r.transport.next != nil {
		next = *r.transport.next
	}
	return output{
		{"NrTracks", tracks},
		{"MediaDuration", formatClock(media.duration)},
		{"CurrentURI", media.uri},
		{"CurrentURIMetaData", media.meta},
		{"NextURI", next.uri},
		{"NextURIMetaData", next.meta},
		{"PlayMedium", "NETWORK"},
		{"RecordMedium", "NOT_IMPLEMENTED"},
		{"WriteStatus", "NOT_IMPLEMENTED"},
	}, upnpOK
}
