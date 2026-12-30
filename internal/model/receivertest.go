package model

import "time"

// States of a receiver test.
const (
	TestIdle      = "idle" // None ran since the start of yamusi.
	TestPreparing = "preparing"
	TestRunning   = "running"
	TestRestoring = "restoring"
	TestDone      = "done"
)

// Outcomes of a receiver test.
const (
	TestPassed   = "passed"
	TestProblems = "problems"
	TestStopped  = "stopped"
	TestFailed   = "failed"
)

// ReceiverTest is the receiver test that runs now, or the last one.
type ReceiverTest struct {
	ID        string     `json:"id"`
	State     string     `json:"state" enum:"idle,preparing,running,restoring,done"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	// Receivers are the ones that it tests.
	Receivers []TestReceiver `json:"receivers"`
	Current   *TestStep      `json:"current,omitempty" doc:"What it does right now"`
	Results   []TestResult   `json:"results"`
	Question  *TestQuestion  `json:"question,omitempty" doc:"Set while it waits for an answer"`
	Outcome   string         `json:"outcome,omitempty" enum:"passed,problems,stopped,failed" doc:"Set when it is done"`
	Problem   string         `json:"problem,omitempty" doc:"Why it stopped or failed, for people"`
	Report    string         `json:"report,omitempty" doc:"Plain text without names, addresses, or IDs. Set when it is done"`
}

// TestReceiver is a receiver that is tested.
type TestReceiver struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TestStep is one test.
type TestStep struct {
	Receiver string `json:"receiver" doc:"The name of the receiver, or of two that are linked"`
	Test     string `json:"test"`
}

// TestResult is how one test ended.
type TestResult struct {
	TestStep
	Outcome string `json:"outcome" enum:"passed,failed,skipped"`
	Detail  string `json:"detail,omitempty"`
}

// TestQuestion asks what people hear.
type TestQuestion struct {
	ID     string    `json:"id"`
	Text   string    `json:"text"`
	EndsAt time.Time `json:"endsAt" doc:"Without an answer until then, the test goes on"`
}

// TestState is what every page needs to know about a receiver test.
type TestState struct {
	State string `json:"state" enum:"preparing,running,restoring"`
	Asks  bool   `json:"asks" doc:"True while it waits for an answer"`
}
