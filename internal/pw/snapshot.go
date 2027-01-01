package pw

import "strconv"

// A Snapshot is the mixer's state at one moment.
type Snapshot struct {
	Connected bool
	Err       error
	Nodes     []Node // ordered by ID
	Cards     []Card // ordered by ID

	// SampleRate is PipeWire's graph sample rate in Hz (from settings
	// metadata clock.force-rate or clock.rate), or 0 if unknown.
	SampleRate int
}

// A Class is the kind of audio node.
type Class int

const (
	Playback Class = iota
	Recording
	Sink
	Source
)

// A Node is an audio stream or device.
type Node struct {
	ID       uint32
	Class    Class
	Name     string
	Props    map[string]string
	Client   string
	Title    string
	JACK     bool
	Channels []Channel
	Mute     bool
	Default  bool
	State    State
	Routes   []Route
	Route    int // active index in Routes, or -1

	// Active reports whether the node processes audio for more than level
	// meters: a stream that runs, or a device that runs with a running
	// stream or other client linked to it.
	Active bool

	// From lists, in order, the nodes that link audio into a recording
	// stream, and To the nodes a playback stream links audio into, leaving
	// out level meters.
	From, To []uint32

	// EQBands lists equalizer bands exposed by a PipeWire filter-chain node,
	// ordered by frequency.
	EQBands []EQBand

	// HasEQPreamp reports whether the filter-chain node exposes the
	// EQPreampKey control used for auto-gain attenuation, and EQPreamp is its
	// current linear gain (1.0 = 0 dB).
	HasEQPreamp bool
	EQPreamp    float64

	// Target is the default metadata's target.object for this node (a sink's
	// object.serial or node.name), or "" when not pinned.
	Target string
}

// EQPreampKey is the SPA_PROP_params control key for pipmix's auto-gain preamp.
const EQPreampKey = "eq_preamp:Gain 1"

// An EQBand is one equalizer band on a filter-chain node.
type EQBand struct {
	Name    string  // filter node name, e.g. "eq_band_1"
	GainKey string  // SPA_PROP_params key for Gain, e.g. "eq_band_1:Gain"
	Freq    float64 // center/corner frequency in Hz, or 0 if unknown
	Q       float64 // Q factor, or 0 if unknown
	Gain    float64 // gain in dB
	Min     float64 // minimum gain in dB
	Max     float64 // maximum gain in dB
}

// PropProcessName is the property in Node.Props that names the local
// process of a stream from PipeWire's ALSA plugin, which names its streams
// generically. pipmix reads it from /proc.
const PropProcessName = "pipmix.process.name"

// A State is a node's processing state.
type State int

const (
	StateError     State = -1
	StateCreating  State = 0
	StateSuspended State = 1
	StateIdle      State = 2
	StateRunning   State = 3
)

var stateNames = [...]string{"error", "creating", "suspended", "idle", "running"}

func (s State) String() string {
	if i := int(s) + 1; i >= 0 && i < len(stateNames) {
		return stateNames[i]
	}
	return "state(" + strconv.Itoa(int(s)) + ")"
}

// A Channel is one channel's volume on the cubic scale (1 is 100%).
type Channel struct {
	Name   string
	Volume float64
}

// A Route is a port of a sound card.
type Route struct {
	Index       int32
	Name        string
	Description string
	Available   bool
}

// A Card is an audio device and its profiles.
type Card struct {
	ID       uint32
	Title    string
	Profiles []Profile
	Profile  int // active index in Profiles, or -1
}

// A Profile is a configuration of a card.
type Profile struct {
	Index       int32
	Name        string
	Description string
	Available   bool
}
