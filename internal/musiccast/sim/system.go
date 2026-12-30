package sim

import (
	"encoding/json/v2"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func (r *Receiver) getDeviceInfo(arguments) (answer, yxc.Code) { return r.device, codeOK }

func (r *Receiver) getFeatures(arguments) (answer, yxc.Code) {
	var report answer
	if err := json.Unmarshal(r.features.Raw, &report); err != nil {
		return nil, yxc.CodeInternalError
	}
	return report, codeOK
}

func (r *Receiver) getFuncStatus(arguments) (answer, yxc.Code) {
	status := answer{}
	for _, name := range r.features.System.Funcs {
		switch name {
		case "headphone":
			status[name] = false
		case "hdmi_out_1", "hdmi_out_2", "hdmi_out_3":
			status[name] = true
		case "speaker_pattern":
			status[name] = 1
		case yxc.FuncPartyMode:
			status[name] = r.party
		case yxc.FuncPartyMute:
			status[name] = r.partyMute
		}
	}
	return status, codeOK
}

func (r *Receiver) getNameText(args arguments) (answer, yxc.Code) {
	if id := args.Get("id"); id != "" {
		if r.zone(id) != nil {
			return answer{"id": id, "text": r.zoneName(id)}, codeOK
		}
		if _, ok := r.features.Input(id); ok {
			return answer{"id": id, "text": inputName(id)}, codeOK
		}
		return nil, yxc.CodeInvalidParameter
	}
	var zones, inputs, programs []answer
	for _, z := range r.zones {
		zones = append(zones, answer{"id": z.id, "text": r.zoneName(z.id)})
	}
	for _, input := range r.features.System.Inputs {
		inputs = append(inputs, answer{"id": input.ID, "text": inputName(input.ID)})
	}
	for _, program := range r.mainZone().features.SoundPrograms {
		programs = append(programs, answer{"id": program, "text": words(program)})
	}
	return answer{"zone_list": zones, "input_list": inputs, "sound_program_list": programs}, codeOK
}

func (r *Receiver) zoneName(id string) string {
	if name := r.options.ZoneNames[id]; name != "" {
		return name
	}
	if id == yxc.ZoneMain {
		return "Main"
	}
	return words(id)
}

var inputNames = map[string]string{
	"airplay":   "AirPlay",
	"mc_link":   "MC Link",
	"main_sync": "Main Zone Sync",
	"net_radio": "Net Radio",
	"siriusxm":  "SiriusXM",
}

func inputName(id string) string {
	if name, ok := inputNames[id]; ok {
		return name
	}
	if len(id) <= 3 || isHDMI(id) {
		return strings.ToUpper(id)
	}
	return words(id)
}

// words turns an ID such as "village_vanguard" into text.
func words(id string) string {
	parts := strings.Split(id, "_")
	for i, part := range parts {
		if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, " ")
}

func (r *Receiver) getLocationInfo(arguments) (answer, yxc.Code) {
	zones := answer{}
	for _, id := range []string{yxc.ZoneMain, yxc.Zone2, yxc.Zone3, yxc.Zone4} {
		zones[id] = r.zone(id) != nil
	}
	return answer{
		"id":                 "00000000000000000000000000000001",
		"name":               "Simulated home",
		"zone_list":          zones,
		"stereo_pair_status": "none",
	}, codeOK
}

func (r *Receiver) getNetworkStatus(arguments) (answer, yxc.Code) {
	return answer{
		"network_name": r.options.Name,
		"connection":   "wired_lan",
		"dhcp":         true,
		"ip_address":   r.Host(),
		"wireless_lan": answer{"ch": 0, "strength": -1},
		"musiccast_network": answer{
			"ready":       true,
			"device_type": "standard",
		},
	}, codeOK
}
