package main

import (
	"encoding/json"
	"strconv"
	"strings"
)

type candidate struct {
	id, label, kind string
	ordinal         int
	target          object
	preferred       bool
}

func (s *server) resolve(raw json.RawMessage) (object, object) {
	var request struct {
		Kinds, Queries []string
		Context        struct {
			Session string `json:"session_id"`
			Block   string `json:"block_id"`
		}
		Scope struct{ Session, Window string }
	}
	if json.Unmarshal(raw, &request) != nil || len(request.Kinds) == 0 || len(request.Queries) == 0 {
		return nil, failure(400, "bad_request", "expected kinds and queries")
	}
	var contextSession *session
	var contextWindow *window
	if request.Context.Block != "" {
		for _, sess := range s.sessions {
			if w, p := sess.block(request.Context.Block); p != nil {
				contextSession, contextWindow = sess, w
				break
			}
		}
	}
	if contextSession == nil {
		contextSession = s.sessions[request.Context.Session]
		if contextSession != nil {
			contextWindow = contextSession.active
		}
	}
	var sessionCandidates []candidate
	for _, sess := range s.sessions {
		sessionCandidates = append(sessionCandidates, candidate{id: sess.id, label: sess.label, kind: "session",
			target: object{"kind": "session", "session_id": sess.id, "label": sess.label}, preferred: contextSession == nil || contextSession == sess})
	}
	var scoped []candidate
	if request.Scope.Session != "" {
		scoped = matchCandidates(sessionCandidates, request.Scope.Session)
	}
	var candidates []candidate
	defaultKind := ""
	for _, kind := range []string{"block", "window", "session"} {
		for _, requested := range request.Kinds {
			if requested == kind && defaultKind == "" {
				defaultKind = kind
			}
		}
	}
	for _, kind := range request.Kinds {
		if kind == "session" {
			candidates = append(candidates, sessionCandidates...)
			continue
		}
		if kind != "window" && kind != "block" {
			continue
		}
		for _, sess := range s.sessions {
			if request.Scope.Session != "" && (len(scoped) != 1 || scoped[0].id != sess.id) {
				continue
			}
			if request.Scope.Session == "" && contextSession != nil && contextSession != sess {
				continue
			}
			active := sess.active
			if contextSession == sess && contextWindow != nil {
				active = contextWindow
			}
			var windows []candidate
			for i, w := range sess.windows {
				windows = append(windows, candidate{id: w.id, label: w.label, kind: "window", ordinal: i + 1, preferred: w == active,
					target: object{"kind": "window", "session_id": sess.id, "window_id": w.id, "label": w.label, "ordinal": i + 1}})
			}
			if request.Scope.Window != "" {
				windows = matchCandidates(windows, request.Scope.Window)
				if len(windows) != 1 {
					continue
				}
			}
			if kind == "window" {
				candidates = append(candidates, windows...)
				continue
			}
			for _, win := range windows {
				w := sess.windowByID(win.id)
				for _, p := range w.root.blocks() {
					focused := p == w.focused
					if contextWindow == w && request.Context.Block != "" && request.Scope.Window == "" {
						focused = p.id == request.Context.Block
					}
					candidates = append(candidates, candidate{id: p.id, label: p.label, kind: "block",
						preferred: (win.preferred || request.Scope.Window != "") && focused,
						target:    object{"kind": "block", "session_id": sess.id, "window_id": w.id, "block_id": p.id, "label": p.label, "where": "window " + strconv.Itoa(win.ordinal)}})
				}
			}
		}
	}
	results := make([]object, 0, len(request.Queries))
	for _, query := range request.Queries {
		var found []candidate
		if strings.TrimSpace(query) == "" {
			for _, c := range candidates {
				if c.kind == defaultKind && c.preferred {
					found = append(found, c)
				}
			}
		} else {
			found = matchCandidates(candidates, query)
		}
		result := object{"query": query, "status": "not_found"}
		if len(found) == 1 {
			result["status"], result["target"] = "resolved", found[0].target
		}
		if len(found) > 1 {
			targets := make([]object, 0, len(found))
			for _, c := range found {
				targets = append(targets, c.target)
			}
			result["status"], result["candidates"] = "ambiguous", targets
		}
		results = append(results, result)
	}
	return object{"results": results}, nil
}

func matchCandidates(candidates []candidate, query string) []candidate {
	var exact, labels, ordinals, suffixes []candidate
	for _, c := range candidates {
		switch {
		case c.id == query:
			exact = append(exact, c)
		case strings.EqualFold(c.label, query):
			labels = append(labels, c)
		case c.ordinal > 0 && strconv.Itoa(c.ordinal) == query:
			ordinals = append(ordinals, c)
		case len(query) >= 4 && strings.HasSuffix(c.id, query):
			suffixes = append(suffixes, c)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(labels) > 0 {
		return labels
	}
	if len(ordinals) > 0 {
		return ordinals
	}
	return suffixes
}
