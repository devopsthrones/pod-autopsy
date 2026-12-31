package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"time"
)

type objectMeta struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	UID       string    `json:"uid"`
	Created   time.Time `json:"creationTimestamp"`
}

type pod struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Node string `json:"nodeName"`
	} `json:"spec"`
	Status struct {
		Phase     string            `json:"phase"`
		Reason    string            `json:"reason"`
		Normal    []containerStatus `json:"containerStatuses"`
		Init      []containerStatus `json:"initContainerStatuses"`
		Ephemeral []containerStatus `json:"ephemeralContainerStatuses"`
	} `json:"status"`
}

type containerStatus struct {
	Name         string `json:"name"`
	RestartCount int    `json:"restartCount"`
	State        state  `json:"state"`
	LastState    state  `json:"lastState"`
}

type state struct {
	Waiting    *waiting     `json:"waiting"`
	Running    *struct{}    `json:"running"`
	Terminated *termination `json:"terminated"`
}

type waiting struct {
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type termination struct {
	Reason   string    `json:"reason"`
	ExitCode *int      `json:"exitCode"`
	Finished time.Time `json:"finishedAt"`
}

type event struct {
	Metadata  objectMeta `json:"metadata"`
	Reason    string     `json:"reason"`
	Message   string     `json:"message"`
	Type      string     `json:"type"`
	Count     int        `json:"count"`
	Last      time.Time  `json:"lastTimestamp"`
	EventTime time.Time  `json:"eventTime"`
	First     time.Time  `json:"firstTimestamp"`
	Series    *struct {
		Last  time.Time `json:"lastObservedTime"`
		Count int       `json:"count"`
	} `json:"series"`
}

type containerReport struct {
	Name         string       `json:"name"`
	Kind         string       `json:"kind"`
	State        string       `json:"state"`
	Restarts     int          `json:"restarts"`
	Diagnosis    string       `json:"diagnosis"`
	Confidence   string       `json:"confidence"`
	Waiting      *waiting     `json:"waiting,omitempty"`
	NextStep     string       `json:"nextStep,omitempty"`
	Termination  *termination `json:"termination,omitempty"`
	PreviousLogs *string      `json:"previousLogs,omitempty"`
}

type timelineEntry struct {
	At     *time.Time `json:"at,omitempty"`
	Title  string     `json:"title"`
	Detail string     `json:"detail"`
	Level  string     `json:"level"`
	Count  int        `json:"count,omitempty"`
}

type report struct {
	Pod        string            `json:"pod"`
	Namespace  string            `json:"namespace"`
	Node       string            `json:"node"`
	Phase      string            `json:"phase"`
	Reason     string            `json:"reason"`
	Demo       bool              `json:"demo"`
	Containers []containerReport `json:"containers"`
	Timeline   []timelineEntry   `json:"timeline"`
	Warnings   []string          `json:"warnings"`
}

func inspect(ctx context.Context, run runner, namespace, name string, logs bool) (report, error) {
	ns := "--namespace=" + namespace
	data, err := run(ctx, "get", "pod", name, ns, "--output=json")
	if err != nil {
		return report{}, fmt.Errorf("read pod: %w", err)
	}
	var p pod
	if err := json.Unmarshal(data, &p); err != nil {
		return report{}, fmt.Errorf("decode pod: %w", err)
	}
	if p.Metadata.UID == "" || p.Metadata.Name != name || p.Metadata.Namespace != namespace {
		return report{}, fmt.Errorf("kubectl returned a pod without the requested identity")
	}

	var events struct {
		Items []event `json:"items"`
	}
	eventQuery := url.Values{"fieldSelector": {"involvedObject.uid=" + p.Metadata.UID}}
	data, err = run(ctx, "get", "--raw", "/api/v1/namespaces/"+namespace+"/events?"+eventQuery.Encode())
	if err == nil {
		err = json.Unmarshal(data, &events)
	}
	var eventWarning string
	if err != nil {
		eventWarning = fmt.Sprintf("Pod events unavailable: %v", err)
		events.Items = nil
	}

	result := buildReport(p, events.Items)
	if eventWarning != "" {
		result.Warnings = append(result.Warnings, eventWarning)
	}
	if logs {
		for i := range result.Containers {
			container := &result.Containers[i]
			if container.Restarts == 0 {
				continue
			}
			if ctx.Err() != nil {
				result.Warnings = append(result.Warnings, "Time limit reached before all previous logs could be read.")
				break
			}
			data, err := run(ctx, "logs", name, ns, "--container="+container.Name, "--previous", "--tail=60", "--limit-bytes=8192")
			if err != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("Previous logs for %s unavailable: %v", container.Name, err))
				continue
			}
			text := string(data)
			container.PreviousLogs = &text
		}
	}
	return result, nil
}

func firstTime(values ...time.Time) *time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return &value
		}
	}
	return nil
}

func eventTime(e event) *time.Time {
	if e.Series != nil && !e.Series.Last.IsZero() {
		return &e.Series.Last
	}
	return firstTime(e.Last, e.EventTime, e.First, e.Metadata.Created)
}

func buildReport(p pod, events []event) report {
	result := report{
		Pod: p.Metadata.Name, Namespace: p.Metadata.Namespace, Node: p.Spec.Node,
		Phase: p.Status.Phase, Reason: p.Status.Reason,
		Containers: []containerReport{}, Timeline: []timelineEntry{}, Warnings: []string{},
	}
	if at := firstTime(p.Metadata.Created); at != nil {
		result.Timeline = append(result.Timeline, timelineEntry{At: at, Title: "Pod created", Level: "info"})
	}
	for _, e := range events {
		count := e.Count
		if e.Series != nil && e.Series.Count > 0 {
			count = e.Series.Count
		}
		level := "info"
		if e.Type == "Warning" {
			level = "warning"
		}
		result.Timeline = append(result.Timeline, timelineEntry{At: eventTime(e), Title: e.Reason, Detail: e.Message, Level: level, Count: count})
	}
	for _, group := range []struct {
		kind     string
		statuses []containerStatus
	}{{"app", p.Status.Normal}, {"init", p.Status.Init}, {"ephemeral", p.Status.Ephemeral}} {
		for _, status := range group.statuses {
			c := summarize(status, group.kind, events)
			result.Containers = append(result.Containers, c)
			if t := c.Termination; t != nil {
				detail := t.Reason
				if t.ExitCode != nil {
					if detail != "" {
						detail += " · "
					}
					detail += fmt.Sprintf("exit code %d", *t.ExitCode)
				}
				result.Timeline = append(result.Timeline, timelineEntry{
					At: firstTime(t.Finished), Title: c.Name + " terminated", Detail: detail, Level: c.Confidence,
				})
			}
		}
	}
	sort.SliceStable(result.Timeline, func(i, j int) bool {
		a, b := result.Timeline[i].At, result.Timeline[j].At
		return a != nil && (b == nil || a.After(*b))
	})
	return result
}

func summarize(status containerStatus, kind string, events []event) containerReport {
	c := containerReport{
		Name: status.Name, Kind: kind, Restarts: status.RestartCount, State: "Unknown",
		Termination: status.State.Terminated, Confidence: "unknown", Diagnosis: "No termination recorded.",
	}
	switch {
	case status.State.Terminated != nil:
		c.State = "Terminated"
	case status.State.Waiting != nil:
		c.State = "Waiting"
		c.Waiting = status.State.Waiting
		c.NextStep = waitingNextStep(c.Waiting.Reason)
	case status.State.Running != nil:
		c.State = "Running"
	}
	if c.Termination == nil {
		c.Termination = status.LastState.Terminated
	}
	t := c.Termination
	if t == nil {
		return c
	}
	if t.Reason == "OOMKilled" {
		c.Confidence, c.Diagnosis = "confirmed", "Kubernetes reports an out-of-memory kill."
		return c
	}
	for _, e := range events {
		at := eventTime(e)
		if e.Reason != "Killing" || at == nil || t.Finished.IsZero() {
			continue
		}
		delta := t.Finished.Sub(*at)
		if delta < -5*time.Second || delta > 60*time.Second {
			continue
		}
		for _, probe := range []string{"liveness", "startup"} {
			if e.Message == "Container "+c.Name+" failed "+probe+" probe, will be restarted" {
				c.Confidence, c.Diagnosis = "likely", "A matching "+probe+" probe restart event is close to this termination."
				return c
			}
		}
	}
	switch {
	case t.Reason == "Completed" && t.ExitCode != nil && *t.ExitCode == 0:
		c.Confidence, c.Diagnosis = "confirmed", "Process exited successfully; the trigger is not known."
	case t.ExitCode != nil && *t.ExitCode == 137:
		c.Diagnosis = "Exit code 137 is consistent with SIGKILL but does not establish an OOM kill."
	case t.Reason != "":
		c.Diagnosis = "Kubernetes reported " + t.Reason + "; the trigger is not known."
	default:
		c.Diagnosis = "Termination recorded, but the cause is not known."
	}
	return c
}

func waitingNextStep(reason string) string {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName":
		return "Check the image name and tag, registry access, and image pull secrets."
	case "CrashLoopBackOff":
		return "Check the last termination and previous logs. Backoff delays the next restart; it is not the cause."
	case "CreateContainerConfigError":
		return "Check that the referenced Secrets, ConfigMaps, and keys exist in this namespace."
	case "ContainerCreating", "PodInitializing":
		return "If the wait persists, check pod events for volume, sandbox, or init-container failures."
	default:
		return ""
	}
}

func demoReport() report {
	finished := time.Now().UTC().Truncate(time.Second).Add(-90 * time.Second)
	var p pod
	p.Metadata = objectMeta{Name: "checkout-demo", Namespace: "sandbox", Created: finished.Add(-8 * time.Minute)}
	p.Spec.Node, p.Status.Phase = "demo-worker", "Running"
	exit := 137
	p.Status.Normal = []containerStatus{
		{Name: "checkout", RestartCount: 3, State: state{Waiting: &waiting{Reason: "CrashLoopBackOff", Message: "Back-off restarting failed container checkout"}},
			LastState: state{Terminated: &termination{Reason: "OOMKilled", ExitCode: &exit, Finished: finished}}},
		{Name: "metrics", RestartCount: 1, State: state{Running: &struct{}{}},
			LastState: state{Terminated: &termination{Reason: "Error", ExitCode: &exit, Finished: finished.Add(-20 * time.Second)}}},
	}
	result := buildReport(p, []event{
		{Reason: "Killing", Message: "Container metrics failed liveness probe, will be restarted",
			Type: "Normal", Last: finished.Add(-22 * time.Second)},
		{Reason: "Unhealthy", Message: "Liveness probe failed: HTTP probe returned status code 503",
			Type: "Warning", Count: 3, Last: finished.Add(-23 * time.Second)},
	})
	result.Demo = true
	return result
}
