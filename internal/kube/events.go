package kube

import (
	"context"
	"net/url"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Event struct {
	UID, Namespace, Kind, Name, Type, Reason, Message, Source string
	Count                                                     int32
	First, Last                                               time.Time
}

type Events struct {
	Items     []Event
	State     State
	Truncated bool
}

func eventQuery(uid, token string) string {
	q := url.Values{"limit": {pageLimit}}
	if uid != "" {
		q.Set("fieldSelector", "involvedObject.uid="+uid)
	}
	if token != "" {
		q.Set("continue", token)
	}
	return q.Encode()
}

func (g readPolicy) eventRoute(path, raw string) bool {
	path, ok := strings.CutPrefix(path, g.origin.Path+"/api/v1/")
	if !ok {
		return false
	}
	if path != "events" {
		ns, ok := strings.CutPrefix(path, "namespaces/")
		ns, scoped := strings.CutSuffix(ns, "/events")
		if !ok || !scoped || len(validation.IsDNS1123Label(ns)) != 0 {
			return false
		}
	}
	if len(raw) > 3*maxContinuation+320 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return false
	}
	uid, scoped := strings.CutPrefix(q.Get("fieldSelector"), "involvedObject.uid=")
	token := q.Get("continue")
	return (!scoped || len(validation.IsDNS1123Subdomain(uid)) == 0) &&
		(token == "" || validContinuation(token)) && eventQuery(uid, token) == raw
}

func (c *Client) Events(ctx context.Context, namespace, uid string) Events {
	if namespace != "" && len(validation.IsDNS1123Label(namespace)) != 0 ||
		uid != "" && len(validation.IsDNS1123Subdomain(uid)) != 0 {
		return Events{State: Forbidden}
	}
	path := c.endpoint.Path + "/api/v1"
	if namespace != "" {
		path += "/namespaces/" + namespace
	}
	path += "/events"
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	out := Events{State: Responded}
	seen := map[string]bool{}
	token := ""
	for range maxPages {
		var list corev1.EventList
		if state := c.get(ctx, path, eventQuery(uid, token), maxPageBytes, &list); state != Responded {
			out.State, out.Truncated = state, token != ""
			return out
		}
		if list.APIVersion != "v1" || list.Kind != "EventList" || list.Items == nil || len(list.Items) > maxPageObjects {
			out.State, out.Truncated = Unexpected, token != ""
			return out
		}
		for _, e := range list.Items {
			if namespace != "" && e.Namespace != namespace || uid != "" && string(e.InvolvedObject.UID) != uid {
				continue
			}
			out.Items = append(out.Items, projectEvent(e))
		}
		token = list.Continue
		if token == "" {
			return out
		}
		if !validContinuation(token) || seen[token] {
			out.State, out.Truncated = Unexpected, true
			return out
		}
		seen[token] = true
	}
	out.Truncated = true
	return out
}

func projectEvent(e corev1.Event) Event {
	out := Event{
		UID: string(e.InvolvedObject.UID), Namespace: e.Namespace, Kind: e.InvolvedObject.Kind,
		Name: e.InvolvedObject.Name, Type: e.Type, Reason: e.Reason, Message: e.Message,
		Source: e.ReportingController, Count: max(1, e.Count), First: e.FirstTimestamp.Time, Last: e.LastTimestamp.Time,
	}
	if out.Source == "" {
		out.Source = e.Source.Component
	}
	if out.First.IsZero() {
		out.First = e.EventTime.Time
	}
	if out.First.IsZero() {
		out.First = e.CreationTimestamp.Time
	}
	if e.Series != nil {
		out.Count = max(out.Count, e.Series.Count)
		out.Last = e.Series.LastObservedTime.Time
	}
	if out.Last.IsZero() {
		out.Last = out.First
	}
	return out
}
