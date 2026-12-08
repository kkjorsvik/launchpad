package reporting

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/version"
)

const (
	releaseLimit       = 128 * 1024
	legacyReleaseLimit = 16 * 1024
	observationLimit   = 64 * 1024
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)
var shortCode = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

const usage = `launchpad-report [--url URL] [--timeout 15s] [--retries 2] [--allow-local-http] COMMAND

Commands:
  version
  identity
  prepare woodpecker|github-actions --target FILE --output NEW_DIR --digest SHA256 [--job deploy] [--attempt N] [--object-version VERSION] [--omit-url]
  release register --service ID --input FILE|-
  observation submit --input FILE|-
  observation start|progress|complete|fail|rollback --header FILE|- --event-id ID --sequence N --occurred-at RFC3339
    progress: --stage CODE
    complete: --effect changed|unchanged (default changed)
    fail: --failure-code CODE [--effect unknown|changed|unchanged]
    rollback: --failure-code CODE (reported successful restoration)
Environment:
  LAUNCHPAD_API_URL
  exactly one of LAUNCHPAD_MACHINE_CREDENTIAL or LAUNCHPAD_MACHINE_CREDENTIAL_FILE
Use observation submit for advanced/multi-event JSON. Timestamps and IDs must be stable across retries.
`

func flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	return f
}

// Run writes exactly one JSON object to stdout on success or a fixed error
// object to stderr on failure. Help is the only non-JSON output.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, lookup func(string) (string, bool)) int {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		if err := version.Write(stdout); err != nil {
			return ExitInternal
		}
		return ExitOK
	}
	result, credential, err := run(ctx, args, stdin, lookup)
	if err != nil {
		_ = json.NewEncoder(stderr).Encode(struct {
			Error string `json:"error"`
		}{err.code})
		return err.exit
	}
	if result == nil {
		if _, e := io.WriteString(stdout, usage); e != nil {
			return ExitInternal
		}
		return ExitOK
	}
	raw, e := json.Marshal(result)
	if e != nil || (credential != "" && containsCredential(raw, credential)) {
		_, _ = io.WriteString(stderr, "{\"error\":\"unsafe_response\"}\n")
		return ExitInternal
	}
	if _, e := stdout.Write(append(raw, '\n')); e != nil {
		_, _ = io.WriteString(stderr, "{\"error\":\"output_unavailable\"}\n")
		return ExitInternal
	}
	return ExitOK
}

type operation struct {
	method, path string
	body         []byte
	release      bool
	kind         string
}

func run(ctx context.Context, args []string, stdin io.Reader, lookup func(string) (string, bool)) (any, string, *failure) {
	f := flags("launchpad-report")
	defaultURL, _ := lookup("LAUNCHPAD_API_URL")
	apiURL := f.String("url", defaultURL, "")
	timeout := f.Duration("timeout", 15*time.Second, "")
	retries := f.Int("retries", 2, "")
	allowLocal := f.Bool("allow-local-http", false, "")
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		return nil, "", nil
	}
	if err := f.Parse(args); err != nil || *timeout < time.Millisecond || *timeout > 2*time.Minute || *retries < 0 || *retries > 5 || f.NArg() == 0 {
		return nil, "", fail("invalid_arguments", ExitUsage)
	}
	if f.Arg(0) == "prepare" {
		return prepareIntegration(f.Args()[1:], stdin, lookup)
	}
	op, err := parseOperation(f.Args(), stdin)
	if err != nil {
		return nil, "", err
	}
	credential, err := credentialFromEnvironment(lookup)
	if err != nil {
		return nil, "", err
	}
	if containsCredential([]byte(*apiURL), credential) || strings.Contains(op.path, credential) || containsCredential([]byte(op.path), credential) || containsCredential(op.body, credential) {
		return nil, credential, fail("credential_in_request", ExitUsage)
	}
	c, err := newClient(*apiURL, credential, *allowLocal, *timeout, *retries)
	if err != nil {
		return nil, credential, err
	}
	defer c.close()
	raw, status, err := c.request(ctx, op.method, op.path, op.body, op.release)
	if err != nil {
		return nil, credential, err
	}
	output, err := parseOutput(op, raw, status, credential)
	return output, credential, err
}
func parseOperation(args []string, stdin io.Reader) (operation, *failure) {
	invalid := func() (operation, *failure) { return operation{}, fail("invalid_arguments", ExitUsage) }
	if len(args) == 1 && args[0] == "identity" {
		return operation{method: http.MethodGet, path: "/v1/machine/self", kind: "identity"}, nil
	}
	if len(args) < 2 {
		return invalid()
	}
	switch args[0] {
	case "release":
		if args[1] != "register" {
			return invalid()
		}
		f := flags("register")
		service := f.String("service", "", "")
		input := f.String("input", "", "")
		if f.Parse(args[2:]) != nil || f.NArg() != 0 || !identifier.MatchString(*service) || *service == "." || *service == ".." || *input == "" {
			return invalid()
		}
		raw, err := readInput(*input, stdin, releaseLimit)
		if err != nil {
			return operation{}, err
		}
		obj, err := object(raw)
		if err != nil {
			return operation{}, err
		}
		if (obj["artifacts"] == nil || string(obj["artifacts"]) == "null") && len(raw) > legacyReleaseLimit {
			return operation{}, fail("invalid_input", ExitInvalid)
		}
		return operation{method: http.MethodPost, path: "/v1/machine/services/" + *service + "/releases", body: raw, release: true, kind: "release"}, nil
	case "observation":
		if args[1] == "submit" {
			f := flags("submit")
			input := f.String("input", "", "")
			if f.Parse(args[2:]) != nil || f.NArg() != 0 || *input == "" {
				return invalid()
			}
			raw, err := readInput(*input, stdin, observationLimit)
			if err != nil {
				return operation{}, err
			}
			if _, err := object(raw); err != nil {
				return operation{}, err
			}
			return observationOperation(raw), nil
		}
		return singleEvent(args[1], args[2:], stdin)
	}
	return invalid()
}
func observationOperation(raw []byte) operation {
	return operation{method: http.MethodPost, path: "/v1/deployment-observations", body: raw, kind: "observation"}
}
func readInput(path string, stdin io.Reader, limit int) ([]byte, *failure) {
	r := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, fail("input_unavailable", ExitInvalid)
		}
		defer f.Close()
		r = f
	}
	raw, err := readBounded(r, limit)
	if err != nil {
		return nil, fail("invalid_input", ExitInvalid)
	}
	return raw, nil
}
func object(raw []byte) (map[string]json.RawMessage, *failure) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, fail("invalid_input", ExitInvalid)
	}
	return obj, nil
}
func singleEvent(command string, args []string, stdin io.Reader) (operation, *failure) {
	invalid := func() (operation, *failure) { return operation{}, fail("invalid_arguments", ExitUsage) }
	f := flags(command)
	header := f.String("header", "", "")
	id := f.String("event-id", "", "")
	seq := f.Int("sequence", 0, "")
	occurred := f.String("occurred-at", "", "")
	stage, effect, failureCode := "", "", ""
	switch command {
	case "start":
	case "progress":
		f.StringVar(&stage, "stage", "", "")
	case "complete":
		f.StringVar(&effect, "effect", "changed", "")
	case "fail":
		f.StringVar(&effect, "effect", "unknown", "")
		f.StringVar(&failureCode, "failure-code", "", "")
	case "rollback":
		f.StringVar(&failureCode, "failure-code", "", "")
	default:
		return invalid()
	}
	if f.Parse(args) != nil || f.NArg() != 0 || *header == "" || !identifier.MatchString(*id) || *seq < 1 || *seq > 2147483647 {
		return invalid()
	}
	at, e := time.Parse(time.RFC3339Nano, *occurred)
	if e != nil || at.IsZero() {
		return invalid()
	}
	kind := "finished"
	data := map[string]any{}
	switch command {
	case "start":
		kind = "started"
	case "progress":
		if !shortCode.MatchString(stage) {
			return invalid()
		}
		kind = "progress"
		data["stage"] = stage
	case "complete":
		switch effect {
		case "changed":
			data["result"] = "succeeded"
		case "unchanged":
			data["result"] = "no_change"
		default:
			return invalid()
		}
		data["destination_effect"] = effect
	case "fail":
		if !shortCode.MatchString(failureCode) || (effect != "unknown" && effect != "changed" && effect != "unchanged") {
			return invalid()
		}
		data["result"] = "failed"
		data["destination_effect"] = effect
		data["failure"] = map[string]string{"code": failureCode}
	case "rollback":
		if !shortCode.MatchString(failureCode) {
			return invalid()
		}
		data["result"] = "rolled_back"
		data["destination_effect"] = "restored"
		data["failure"] = map[string]string{"code": failureCode}
		data["rollback"] = map[string]bool{"attempted": true, "verified": true}
	}
	raw, err := readInput(*header, stdin, observationLimit)
	if err != nil {
		return operation{}, err
	}
	obj, err := object(raw)
	if err != nil {
		return operation{}, err
	}
	if _, exists := obj["events"]; exists {
		return operation{}, fail("header_contains_events", ExitInvalid)
	}
	event := map[string]any{"event_id": *id, "sequence": *seq, "kind": kind, "occurred_at": at.Format(time.RFC3339Nano), "data": data}
	obj["events"], _ = json.Marshal([]any{event})
	raw, e = json.Marshal(obj)
	if e != nil || len(raw) > observationLimit {
		return operation{}, fail("invalid_input", ExitInvalid)
	}
	return observationOperation(raw), nil
}

type identityOutput struct {
	MachineIdentityID    string `json:"machine_identity_id"`
	OrganizationID       string `json:"organization_id"`
	CredentialID         string `json:"credential_id"`
	AuthenticationMethod string `json:"authentication_method"`
	Source               struct {
		System   string `json:"system"`
		Instance string `json:"instance"`
	} `json:"source"`
}
type releaseOutput struct {
	ID        string `json:"id"`
	ServiceID string `json:"service_id"`
}
type eventOutput struct {
	EventID  string `json:"event_id"`
	Sequence int32  `json:"sequence"`
	Outcome  string `json:"outcome"`
}
type observationOutput struct {
	ObservationID string        `json:"observation_id"`
	State         string        `json:"state"`
	Replayed      bool          `json:"replayed"`
	Events        []eventOutput `json:"events"`
}

func parseOutput(op operation, raw []byte, status int, credential string) (any, *failure) {
	invalid := func() (any, *failure) {
		if op.release {
			return nil, fail("release_outcome_unknown", ExitTemporary)
		}
		return nil, fail("invalid_response", ExitTemporary)
	}
	switch op.kind {
	case "identity":
		var out identityOutput
		if status != 200 || json.Unmarshal(raw, &out) != nil || !identifier.MatchString(out.MachineIdentityID) || !identifier.MatchString(out.OrganizationID) || !identifier.MatchString(out.CredentialID) || out.CredentialID != strings.Split(credential, ".")[1] || out.AuthenticationMethod != string(domain.MachineAuthenticationCredential) {
			return invalid()
		}
		if (domain.MachineSource{System: out.Source.System, Instance: out.Source.Instance}).Validate() != nil {
			return invalid()
		}
		return out, nil
	case "release":
		var out releaseOutput
		expected := strings.TrimSuffix(strings.TrimPrefix(op.path, "/v1/machine/services/"), "/releases")
		if status != 201 || json.Unmarshal(raw, &out) != nil || !identifier.MatchString(out.ID) || out.ServiceID != expected {
			return invalid()
		}
		return out, nil
	case "observation":
		var v struct {
			Observation struct {
				ID      string `json:"id"`
				Derived struct {
					State string `json:"state"`
				} `json:"derived"`
			} `json:"observation"`
			Events []eventOutput `json:"events"`
		}
		if json.Unmarshal(raw, &v) != nil || !identifier.MatchString(v.Observation.ID) || len(v.Events) < 1 || len(v.Events) > domain.MaxObservationBatch {
			return invalid()
		}
		switch domain.ObservationResult(v.Observation.Derived.State) {
		case domain.ObservationInProgress, domain.ObservationSucceeded, domain.ObservationFailed, domain.ObservationRolledBack, domain.ObservationCancelled, domain.ObservationNoChange, domain.ObservationRefused, domain.ObservationDisputed:
		default:
			return invalid()
		}
		// Match the server outcomes to the exact submitted event IDs and sequences.
		var sent struct {
			Events []eventOutput `json:"events"`
		}
		if json.Unmarshal(op.body, &sent) != nil || len(sent.Events) != len(v.Events) {
			return invalid()
		}
		allReplay := true
		for i, e := range v.Events {
			if e.EventID != sent.Events[i].EventID || e.Sequence != sent.Events[i].Sequence || !identifier.MatchString(e.EventID) || e.Sequence < 1 {
				return invalid()
			}
			switch e.Outcome {
			case "replayed":
			case "accepted", "accepted_flagged":
				allReplay = false
			default:
				return invalid()
			}
		}
		if (status == 200) != allReplay {
			return invalid()
		}
		return observationOutput{ObservationID: v.Observation.ID, State: v.Observation.Derived.State, Replayed: allReplay, Events: v.Events}, nil
	}
	return nil, fail("internal_error", ExitInternal)
}
