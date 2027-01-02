package cidiagnosis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Recording is one failed check as GitHub answered it, kept for a rehearsal
// (#161, #174). Diagnosing it takes the same path as a real one.
type Recording struct {
	ID      string            `json:"id"`
	Pull    pull              `json:"pull"`
	Commits []json.RawMessage `json:"commits"`
	Files   []json.RawMessage `json:"files"`
	Latest  run               `json:"latest"`
	Run     run               `json:"run"`
	Jobs    []job             `json:"jobs"`
	Commit  json.RawMessage   `json:"commit"`
	// null: GitHub answers 410 for it.
	Log *string `json:"log"`
}

const maxRecording = 1 << 20

// ParseRecording accepts one complete recording.
func ParseRecording(data []byte) (Recording, error) {
	var r Recording
	if len(data) > maxRecording || json.Unmarshal(data, &r) != nil {
		return r, errors.New("the sample is not a readable recording")
	}
	if !ValidRepository(r.Run.Repository.FullName) || r.Pull.Number <= 0 || r.Run.ID <= 0 || r.Run.Attempt <= 0 || len(r.Jobs) == 0 {
		return r, errors.New("the sample is incomplete")
	}
	return r, nil
}

// Task is the question the recording answers.
func (r Recording) Task() Task {
	return Task{Kind: TaskKind, Repository: r.Run.Repository.FullName, PullRequest: r.Pull.Number, RunID: r.Run.ID, Attempt: r.Run.Attempt, HeadSHA: r.Run.HeadSHA}
}

// Replay diagnoses a recording. It opens no connection and has no credential,
// so nothing outside the recording can be read.
func Replay(ctx context.Context, r Recording, maxCalls uint64) (Report, error) {
	task := r.Task()
	reader, err := NewReader(Policy{Repository: task.Repository, Allowed: []string{task.Repository}, Deadline: time.Now().Add(time.Minute), MaxCalls: maxCalls, Transport: recorded{r}}, func(ctx context.Context) error { return ctx.Err() })
	if err != nil {
		return Report{}, err
	}
	return Diagnose(ctx, reader, task), nil
}

// recorded answers from the recording alone.
type recorded struct{ r Recording }

func (t recorded) RoundTrip(req *http.Request) (*http.Response, error) {
	answer := func(code int, header http.Header, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: code, Status: http.StatusText(code), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: req}, nil
	}
	if req.Method != http.MethodGet {
		return nil, errors.New("a rehearsal only reads")
	}
	if req.URL.Host == "sample.blob.core.windows.net" {
		return answer(http.StatusOK, http.Header{}, []byte(*t.r.Log))
	}
	r := t.r
	path, mine := strings.CutPrefix(req.URL.Path, "/repos/"+r.Run.Repository.FullName+"/")
	if req.URL.Host != "api.github.com" || !mine {
		return nil, errors.New("outside the sample")
	}
	var value any
	runPath := "actions/runs/" + strconv.FormatInt(r.Run.ID, 10)
	pullPath := "pulls/" + strconv.Itoa(r.Pull.Number)
	switch {
	case path == pullPath:
		value = r.Pull
	case path == pullPath+"/commits":
		value = r.Commits
	case path == pullPath+"/files":
		value = r.Files
	case path == "actions/runs":
		value = map[string]any{"workflow_runs": []run{r.Latest}}
	case path == runPath:
		value = r.Latest
	case path == fmt.Sprintf("%s/attempts/%d", runPath, r.Run.Attempt):
		value = r.Run
	case path == fmt.Sprintf("%s/attempts/%d/jobs", runPath, r.Run.Attempt):
		value = map[string]any{"total_count": len(r.Jobs), "jobs": r.Jobs}
	case strings.HasPrefix(path, "commits/"):
		value = r.Commit
	case strings.HasPrefix(path, "actions/jobs/") && strings.HasSuffix(path, "/logs"):
		if r.Log == nil {
			return answer(http.StatusGone, http.Header{}, nil)
		}
		return answer(http.StatusFound, http.Header{"Location": {"https://sample.blob.core.windows.net/log"}}, nil)
	default:
		return answer(http.StatusNotFound, http.Header{}, nil)
	}
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return answer(http.StatusOK, http.Header{"Content-Type": {"application/json"}}, body)
}
