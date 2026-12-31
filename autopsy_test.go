package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiagnosisRequiresEvidence(t *testing.T) {
	finish := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	exit := 137
	probe := "Container api failed liveness probe, will be restarted"
	for _, test := range []struct {
		name, reason, eventReason, msg, confidence, diagnosis string
		lag                                                   time.Duration
	}{
		{"OOM wins over nearby probe", "OOMKilled", "Killing", probe, "confirmed", "out-of-memory", time.Second},
		{"exit 137 alone", "Error", "", "", "unknown", "does not establish an OOM", 0},
		{"correlated probe", "Error", "Killing", probe, "likely", "liveness probe", time.Second},
		{"stale event", "Error", "Killing", probe, "unknown", "does not establish an OOM", time.Minute + time.Second},
		{"readiness warning", "Error", "Unhealthy", "Readiness probe failed", "unknown", "does not establish an OOM", time.Second},
		{"different container", "Error", "Killing", "Container api-sidecar failed liveness probe, will be restarted", "unknown", "does not establish an OOM", time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			status := containerStatus{
				Name: "api", RestartCount: 1, State: state{Running: &struct{}{}},
				LastState: state{Terminated: &termination{Reason: test.reason, ExitCode: &exit, Finished: finish}},
			}
			c := summarize(status, "app", []event{{Reason: test.eventReason, Message: test.msg, Last: finish.Add(-test.lag)}})
			if c.State != "Running" || c.Confidence != test.confidence || !strings.Contains(c.Diagnosis, test.diagnosis) {
				t.Fatalf("unexpected report: %+v", c)
			}
		})
	}
}

func TestImagePullWaitingDoesNotImplyRestart(t *testing.T) {
	got := summarize(containerStatus{Name: "api", State: state{Waiting: &waiting{
		Reason: "ImagePullBackOff", Message: "Pull failed: registry denied access",
	}}}, "app", nil)
	if got.Waiting == nil || got.Waiting.Message != "Pull failed: registry denied access" ||
		!strings.Contains(got.NextStep, "image pull secrets") || got.Termination != nil || got.Restarts != 0 {
		t.Fatalf("unexpected image pull report: %+v", got)
	}
}

func TestLiveReport(t *testing.T) {
	const podJSON = `{
	  "metadata":{"name":"api-1","namespace":"default","uid":"abc","creationTimestamp":"2026-01-02T11:00:00Z"},
	  "spec":{"nodeName":"worker-1"},
	  "status":{"phase":"Running",
	    "containerStatuses":[{"name":"api","restartCount":1,"state":{"waiting":{"reason":"CrashLoopBackOff","message":"Restart delayed"}},
	      "lastState":{"terminated":{"reason":"OOMKilled","exitCode":137,"finishedAt":"2026-01-02T11:30:00Z"}}}],
	    "initContainerStatuses":[{"name":"setup","restartCount":0,
	      "state":{"terminated":{"reason":"Completed","exitCode":0,"finishedAt":"2026-01-02T11:01:00Z"}}}]
	  }
	}`
	const eventsJSON = `{"items":[{"reason":"BackOff","type":"Warning","message":"Restart delayed",
	  "eventTime":"2026-01-02T11:25:00Z","series":{"count":4,"lastObservedTime":"2026-01-02T11:31:00Z"}}]}`
	for _, logs := range []bool{false, true} {
		t.Run(fmt.Sprintf("logs=%t", logs), func(t *testing.T) {
			var commands []string
			run := func(_ context.Context, args ...string) ([]byte, error) {
				command := strings.Join(args, " ")
				commands = append(commands, command)
				switch command {
				case "get pod api-1 --namespace=default --output=json":
					return []byte(podJSON), nil
				case "get --raw /api/v1/namespaces/default/events?fieldSelector=involvedObject.uid%3Dabc":
					return []byte(eventsJSON), nil
				case "logs api-1 --namespace=default --container=api --previous --tail=60 --limit-bytes=8192":
					return []byte("<script>plain log text</script>\n"), nil
				default:
					return nil, fmt.Errorf("unexpected command: %s", command)
				}
			}
			host := "127.0.0.1:8080"
			w := httptest.NewRecorder()
			handler(host, run).ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/api/autopsy?namespace=default&pod=api-1&logs="+fmt.Sprint(logs), nil))
			if w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
			var got report
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Demo || got.Node != "worker-1" || len(got.Containers) != 2 || len(got.Warnings) != 0 {
				t.Fatalf("unexpected pod report: %+v", got)
			}
			if got.Containers[0].Confidence != "confirmed" || got.Containers[1].Kind != "init" || got.Containers[1].Termination.ExitCode == nil || *got.Containers[1].Termination.ExitCode != 0 {
				t.Fatalf("unexpected containers: %+v", got.Containers)
			}
			api := got.Containers[0]
			if api.Waiting == nil || api.Waiting.Reason != "CrashLoopBackOff" || api.Waiting.Message != "Restart delayed" ||
				!strings.Contains(api.NextStep, "it is not the cause") || api.Termination == nil || api.Termination.Reason != "OOMKilled" {
				t.Fatalf("current waiting state and last termination not reported separately: %+v", api)
			}
			length := 2
			if logs {
				length++
			}
			previous := got.Containers[0].PreviousLogs
			if len(commands) != length || (previous != nil) != logs || (logs && *previous != "<script>plain log text</script>\n") {
				t.Fatalf("incorrect log handling: %v, %v", commands, previous)
			}
			var titles []string
			for _, entry := range got.Timeline {
				titles = append(titles, entry.Title)
			}
			if !slices.Equal(titles, []string{"BackOff", "api terminated", "setup terminated", "Pod created"}) || got.Timeline[0].Count != 4 {
				t.Fatalf("unexpected timeline: %+v", got.Timeline)
			}
		})
	}
}

func TestMissingEventsAndLogsDoNotHidePodEvidence(t *testing.T) {
	got, err := inspect(context.Background(), func(_ context.Context, args ...string) ([]byte, error) {
		switch args[1] {
		case "pod":
			return []byte(`{"metadata":{"name":"api","namespace":"default","uid":"abc"},
			  "status":{"containerStatuses":[{"name":"api","restartCount":1,
			    "lastState":{"terminated":{"reason":"OOMKilled"}}}]}}`), nil
		default:
			return nil, fmt.Errorf("permission denied")
		}
	}, "default", "api", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Containers) != 1 || got.Containers[0].Confidence != "confirmed" ||
		len(got.Warnings) != 2 || !strings.Contains(got.Warnings[0], "events unavailable") ||
		!strings.Contains(got.Warnings[1], "Previous logs for api unavailable") {
		t.Fatalf("unexpected partial report: %+v", got)
	}
}

func TestPodSuggestions(t *testing.T) {
	const host = "127.0.0.1:8080"
	for _, test := range []struct {
		name, namespace, stdout string
		err                     error
		status                  int
		body                    string
	}{
		{"sorted within namespace", "staging", "worker-2\napi-1\n", nil, 200, `{"pods":["api-1","worker-2"]}`},
		{"empty namespace", "staging", "", nil, 200, `{"pods":[]}`},
		{"list forbidden", "staging", "", fmt.Errorf("forbidden"), 502, `"error":"list pods in staging: forbidden"`},
		{"invalid namespace", "--help", "", nil, 400, `"error":"Enter a valid Kubernetes namespace."`},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := handler(host, func(_ context.Context, args ...string) ([]byte, error) {
				want := []string{"get", "pods", "--namespace=staging", "--output=custom-columns=NAME:.metadata.name", "--no-headers"}
				if test.status == 400 || !slices.Equal(args, want) {
					t.Fatalf("unexpected kubectl command: %v", args)
				}
				return []byte(test.stdout), test.err
			})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/api/pods?namespace="+test.namespace, nil))
			if w.Code != test.status || !strings.Contains(w.Body.String(), test.body) {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
		})
	}
}

func TestRequestBoundaries(t *testing.T) {
	const host = "127.0.0.1:8080"
	h := handler(host, func(context.Context, ...string) ([]byte, error) {
		t.Fatal("request must not invoke Kubernetes")
		return nil, nil
	})
	for _, test := range []struct {
		name, host, path, site, origin string
		want                           int
	}{
		{"sample", host, "/api/demo", "same-origin", "", 200},
		{"invalid pod", host, "/api/autopsy?namespace=default&pod=--help", "", "", 400},
		{"wrong host", "untrusted.test", "/api/demo", "", "", 403},
		{"cross-origin site", host, "/api/demo", "same-site", "", 403},
		{"cross-origin header", host, "/api/demo", "", "http://untrusted.test", 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "http://"+test.host+test.path, nil)
			r.Header.Set("Sec-Fetch-Site", test.site)
			r.Header.Set("Origin", test.origin)
			h.ServeHTTP(w, r)
			if w.Code != test.want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("HTTP %d, headers %v: %s", w.Code, w.Header(), w.Body)
			}
		})
	}
}

func TestEmbeddedDashboard(t *testing.T) {
	const host = "127.0.0.1:8080"
	h := handler(host, nil)
	for _, asset := range []struct{ path, contentType, marker string }{
		{"/", "text/html", `<script src="./app.js" defer>`},
		{"/app.js", "javascript", `load("/api/demo"`},
		{"/styles.css", "text/css", "@media"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+asset.path, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), asset.contentType) ||
			!strings.Contains(w.Body.String(), asset.marker) {
			t.Errorf("%s: unexpected HTTP %d or asset content (Content-Type %s)", asset.path, w.Code, w.Header().Get("Content-Type"))
		}
	}
}
