package sim

import (
	"encoding/json/v2"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	controlPath     = "/YamahaExtendedControl/v1/"
	descriptionPath = "/MediaRenderer/desc.xml"
	transportPath   = "/AVTransport/ctrl"
	artPath         = "/YamahaRemoteControl/AlbumART/AlbumART.png"

	maxBody = 1 << 20
	// maxCalls keeps a receiver that is polled for days from filling the memory.
	maxCalls = 10_000

	codeOK yxc.Code = 0
)

// Call is a request that a receiver got, whether or not it accepted it.
type Call struct {
	At time.Time
	// Endpoint is the path without its fixed start, such as "main/setInput" or
	// "netusb/getPlayInfo". For AVTransport it is "AVTransport/" and the action.
	Endpoint string
	Query    url.Values
	// Body is the JSON or SOAP of a POST request.
	Body      string
	UserAgent string
	// Code is what the receiver answered: a response_code, or a UPnP error code.
	Code int
}

type answer map[string]any

// arguments are the parameters of a request.
type arguments struct {
	url.Values
	body []byte
	post bool
}

func (a arguments) flag(name string) (value, ok bool) {
	switch a.Get(name) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func (a arguments) number(name string) (int, bool) {
	n, err := strconv.Atoi(a.Get(name))
	return n, err == nil
}

func (r *Receiver) handle(w http.ResponseWriter, req *http.Request) {
	delay, ok := r.beginRequest()
	if !ok {
		breakConnection(w)
		return
	}
	defer r.endRequest()
	if delay > 0 {
		select { // It goes on if the client hangs up, as real receivers do.
		case <-time.After(delay):
		case <-r.ctx.Done():
		}
		if !r.isOnline() {
			breakConnection(w)
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxBody))
	if err != nil {
		http.Error(w, "can't read the request", http.StatusBadRequest)
		return
	}
	switch endpoint, isControl := strings.CutPrefix(req.URL.Path, controlPath); {
	case isControl:
		r.handleControl(w, req, endpoint, body)
	case req.URL.Path == transportPath:
		r.handleTransport(w, req, body)
	case req.URL.Path == descriptionPath:
		r.writeDescription(w)
	case req.URL.Path == artPath:
		writeArt(w)
	default:
		http.NotFound(w, req)
	}
}

// beginRequest returns false if nobody is there to answer. Otherwise, endRequest must follow.
func (r *Receiver) beginRequest() (delay time.Duration, ok bool) {
	r.do(func() {
		if r.offline || r.closed {
			return
		}
		// Close sets closed before it waits, so it knows all requests that get here.
		r.routines.Add(1)
		r.parallel++
		r.maxParallel = max(r.maxParallel, r.parallel)
		delay, ok = r.quirks.Delay, true
	})
	return delay, ok
}

func (r *Receiver) endRequest() {
	r.do(func() { r.parallel-- })
	r.routines.Done()
}

func (r *Receiver) isOnline() (online bool) {
	r.do(func() { online = !r.offline && !r.closed })
	return online
}

// breakConnection hangs up without an answer.
func breakConnection(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	_ = conn.Close()
}

func (r *Receiver) handleControl(w http.ResponseWriter, req *http.Request, endpoint string, body []byte) {
	args := arguments{Values: req.URL.Query(), body: body, post: req.Method == http.MethodPost}
	var out answer
	var code yxc.Code
	r.do(func() {
		r.subscribe(req)
		if code = r.refused(endpoint); code == codeOK {
			out, code = r.control(endpoint, args)
		}
		r.logCall(Call{Endpoint: endpoint, Query: args.Values, Body: string(body),
			UserAgent: req.UserAgent(), Code: int(code)})
	})
	writeAnswer(w, out, code)
}

// writeAnswer sends nothing but the code when it isn't 0, as Yamaha documents.
func writeAnswer(w http.ResponseWriter, out answer, code yxc.Code) {
	full := answer{}
	if code == codeOK {
		maps.Copy(full, out)
	}
	full["response_code"] = int(code)
	text, err := json.Marshal(full, json.Deterministic(true))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(text)
}

// refused returns the code that Refuse asked for, or 0.
func (r *Receiver) refused(endpoint string) yxc.Code {
	if refusal := r.refusals[endpoint]; refusal != nil && take(&refusal.times) {
		return refusal.code
	}
	return codeOK
}

func (r *Receiver) logCall(call Call) {
	call.At = time.Now()
	if len(r.calls) >= maxCalls {
		r.calls = append(r.calls[:0:0], r.calls[maxCalls/2:]...)
	}
	r.calls = append(r.calls, call)
}

type action func(*Receiver, arguments) (answer, yxc.Code)

// control runs a request. The lock is held.
func (r *Receiver) control(endpoint string, args arguments) (answer, yxc.Code) {
	if posted, ok := postActions[endpoint]; ok {
		if !args.post {
			return nil, yxc.CodeInvalidRequest
		}
		return nil, posted(r, args)
	}
	if args.post {
		return nil, yxc.CodeInvalidRequest
	}
	if run, ok := actions[endpoint]; ok {
		return run(r, args)
	}
	id, name, _ := strings.Cut(endpoint, "/")
	if z := r.zone(id); z != nil {
		return r.controlZone(z, name, args)
	}
	return nil, yxc.CodeInvalidRequest
}

// actions holds the GET endpoints outside of the zones.
var actions = map[string]action{
	"system/getDeviceInfo":    (*Receiver).getDeviceInfo,
	"system/getFeatures":      (*Receiver).getFeatures,
	"system/getFuncStatus":    (*Receiver).getFuncStatus,
	"system/getNameText":      (*Receiver).getNameText,
	"system/getLocationInfo":  (*Receiver).getLocationInfo,
	"system/getNetworkStatus": (*Receiver).getNetworkStatus,
	"system/setPartyMode":     (*Receiver).setPartyMode,
	"system/setPartyVolume":   (*Receiver).setPartyVolume,
	"system/setPartyMute":     (*Receiver).setPartyMute,

	"tuner/getPresetInfo": (*Receiver).getTunerPresets,
	"tuner/getPlayInfo":   (*Receiver).getTunerPlayInfo,
	"tuner/setBand":       (*Receiver).setTunerBand,
	"tuner/setFreq":       (*Receiver).setTunerFrequency,
	"tuner/recallPreset":  (*Receiver).recallTunerPreset,
	"tuner/switchPreset":  (*Receiver).switchTunerPreset,
	"tuner/storePreset":   (*Receiver).storeTunerPreset,

	"netusb/getPlayInfo":       (*Receiver).getPlayInfo,
	"netusb/setPlayback":       (*Receiver).setPlayback,
	"netusb/toggleRepeat":      (*Receiver).toggleRepeat,
	"netusb/toggleShuffle":     (*Receiver).toggleShuffle,
	"netusb/getPresetInfo":     (*Receiver).getPresets,
	"netusb/recallPreset":      (*Receiver).recallPreset,
	"netusb/storePreset":       (*Receiver).storePreset,
	"netusb/getRecentInfo":     (*Receiver).getRecentItems,
	"netusb/recallRecentItem":  (*Receiver).recallRecentItem,
	"netusb/getListInfo":       (*Receiver).getList,
	"netusb/setListControl":    (*Receiver).controlList,
	"netusb/getMcPlaylistName": (*Receiver).getPlaylistNames,
	"netusb/getMcPlaylist":     (*Receiver).getPlaylist,
	"netusb/manageMcPlaylist":  (*Receiver).managePlaylist,

	"dist/getDistributionInfo": (*Receiver).getDistributionInfo,
	"dist/startDistribution":   (*Receiver).startDistribution,
	"dist/stopDistribution":    (*Receiver).stopDistribution,
}

// postActions holds the POST endpoints.
var postActions = map[string]func(*Receiver, arguments) yxc.Code{
	"dist/setServerInfo": (*Receiver).setServerInfo,
	"dist/setClientInfo": (*Receiver).setClientInfo,
	"dist/setGroupName":  (*Receiver).setGroupName,
}
