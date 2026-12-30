package sim

import (
	"fmt"
	"io"
	"net/http"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// uuidPrefix is a made-up fixed part. Real receivers have one, too, and end with the device ID.
const uuidPrefix = "00000000-0000-1000-8000-"

func (r *Receiver) uuid() string { return "uuid:" + uuidPrefix + r.deviceID }

// writeDescription sends the UPnP description, in which controllers find the AVTransport service.
func (r *Receiver) writeDescription(w http.ResponseWriter) {
	model, _ := r.device["model_name"].(string)
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = io.WriteString(w, fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:yamaha="urn:schemas-yamaha-com:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMR-1.50</dlna:X_DLNADOC>
    <deviceType>%s</deviceType>
    <friendlyName>%s</friendlyName>
    <manufacturer>Yamaha Corporation</manufacturer>
    <manufacturerURL>http://www.yamaha.com/</manufacturerURL>
    <modelDescription>MusicCast</modelDescription>
    <modelName>%s</modelName>
    <serialNumber>%s</serialNumber>
    <UDN>%s</UDN>
    <serviceList>
      <service>
        <serviceType>%s</serviceType>
        <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/AVTransport/desc.xml</SCPDURL>
        <controlURL>%s</controlURL>
        <eventSubURL>/AVTransport/event</eventSubURL>
      </service>
    </serviceList>
    <presentationURL>http://%s/</presentationURL>
  </device>
  <yamaha:X_device>
    <yamaha:X_URLBase>http://%[8]s/</yamaha:X_URLBase>
    <yamaha:X_serviceList>
      <yamaha:X_service>
        <yamaha:X_specType>urn:schemas-yamaha-com:service:X_YamahaExtendedControl:1</yamaha:X_specType>
        <yamaha:X_yxcControlURL>%[9]s</yamaha:X_yxcControlURL>
        <yamaha:X_yxcVersion>2117    </yamaha:X_yxcVersion>
      </yamaha:X_service>
    </yamaha:X_serviceList>
  </yamaha:X_device>
</root>
`, rendererType, escapeXML(r.friendlyName()), escapeXML(model), r.device["serial_number"], r.uuid(),
		transportService, transportPath, r.Addr(), controlPath))
}

// friendlyName is what the receiver calls itself, which is the name of Main if that has one.
func (r *Receiver) friendlyName() string {
	if name := r.options.ZoneNames[yxc.ZoneMain]; name != "" {
		return name
	}
	return r.options.Name
}
