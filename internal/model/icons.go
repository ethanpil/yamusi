package model

// IconReceiver is the icon of receivers for which nobody chose another one.
const IconReceiver = "Receiver"

// Icons are the built-in icons that groups and receivers can have. The names are also what people
// see. The web app has one more, Home, for Everywhere alone.
var Icons = []string{
	"Living", "Kitchen", "Dining", "Master", "Bedroom", "Baby", "Kids", "Boys", "Girls", "Bath", "Laundry", "Hallway",
	"Basement", "Garage", "Gym", "TV room", "Games", "Party", "Patio", "Backyard", "Frontyard", "Office", "Meeting", "Break",
	IconReceiver,
}
