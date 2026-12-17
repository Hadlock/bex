package main

import (
	"errors"
	"slices"
	"syscall"
)

type launchOptions struct {
	Command []string          `json:"command"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
}

type shellLayout struct {
	Block *struct {
		Flavor  string        `json:"flavor"`
		Options launchOptions `json:"options"`
		Label   string        `json:"label"`
	} `json:"block"`
	Split *struct {
		Direction string      `json:"direction"`
		Before    shellLayout `json:"before"`
		After     shellLayout `json:"after"`
		Ratio     *float64    `json:"ratio"`
	} `json:"split"`
}

type pane struct {
	id, label string
	terminal  *terminal
	hidden    chan struct{}
}

func (p *pane) info(host string) object {
	return object{"block_id": p.id, "label": p.label, "creator_name": terminalCreator, "flavor": shellFlavor, "host_id": host}
}

type layoutNode struct {
	block         *pane
	id, direction string
	ratio         float64
	before, after *layoutNode
}

func (n *layoutNode) key() string {
	if n.block != nil {
		return n.block.id
	}
	return n.id
}

func (n *layoutNode) visit(f func(*pane)) {
	if n.block != nil {
		f(n.block)
		return
	}
	n.before.visit(f)
	n.after.visit(f)
}

func (n *layoutNode) blocks() []*pane {
	var result []*pane
	n.visit(func(p *pane) { result = append(result, p) })
	return result
}

func (n *layoutNode) ids() (blocks, splits []string) {
	blocks, splits = []string{}, []string{}
	var add func(*layoutNode)
	add = func(n *layoutNode) {
		if n.block != nil {
			blocks = append(blocks, n.block.id)
			return
		}
		splits = append(splits, n.id)
		add(n.before)
		add(n.after)
	}
	add(n)
	return
}

func findNode(n **layoutNode, id string) **layoutNode {
	if *n == nil {
		return nil
	}
	if (*n).key() == id {
		return n
	}
	if (*n).block != nil {
		return nil
	}
	if found := findNode(&(*n).before, id); found != nil {
		return found
	}
	return findNode(&(*n).after, id)
}

type removedPane struct {
	branch  layoutNode
	sibling string
	before  bool
}

func removePane(n **layoutNode, id string) (removedPane, bool) {
	root := *n
	if root.block != nil {
		return removedPane{}, false
	}
	if root.before.key() == id {
		*n = root.after
		return removedPane{*root, root.after.key(), true}, true
	}
	if root.after.key() == id {
		*n = root.before
		return removedPane{*root, root.before.key(), false}, true
	}
	if removed, ok := removePane(&root.before, id); ok {
		return removed, true
	}
	return removePane(&root.after, id)
}

func ratioValue(value *float64) (float64, bool) {
	if value == nil || *value == 0 {
		return .5, true
	}
	return *value, *value > 0 && *value < 1
}

func splitDirection(value string) bool { return value == "horizontal" || value == "vertical" }

func validateLayout(spec shellLayout, depth int) int {
	if depth >= 64 || (spec.Block == nil) == (spec.Split == nil) {
		return 0
	}
	if spec.Block != nil {
		if spec.Block.Flavor != shellFlavor {
			return 0
		}
		return 1
	}
	if _, ok := ratioValue(spec.Split.Ratio); !ok || !splitDirection(spec.Split.Direction) {
		return 0
	}
	a, b := validateLayout(spec.Split.Before, depth+1), validateLayout(spec.Split.After, depth+1)
	if a == 0 || b == 0 {
		return 0
	}
	return a + b
}

func openLayout(spec shellLayout) (*layoutNode, error) {
	if spec.Block != nil {
		term, err := newTerminal(spec.Block.Options)
		if err != nil {
			return nil, err
		}
		label := spec.Block.Label
		if label == "" {
			label = "shell"
		}
		return &layoutNode{block: &pane{id: "block:" + uuid(), label: label, terminal: term, hidden: make(chan struct{})}}, nil
	}
	before, err := openLayout(spec.Split.Before)
	if err != nil {
		return nil, err
	}
	after, err := openLayout(spec.Split.After)
	if err != nil {
		before.visit(func(p *pane) { p.terminal.close() })
		return nil, err
	}
	ratio, _ := ratioValue(spec.Split.Ratio)
	return &layoutNode{id: "split:" + uuid(), direction: spec.Split.Direction, ratio: ratio, before: before, after: after}, nil
}

func launchFailure(err error) object {
	if errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.EMFILE) {
		return failure(409, "conflict", "host terminal limit reached: "+err.Error())
	}
	return failure(500, "internal", err.Error())
}

func (n *layoutNode) view(rect [4]float64) object {
	if n.block != nil {
		return object{"rect": rect, "block_id": n.block.id}
	}
	before, after := rect, rect
	dimension := 0
	if n.direction == "vertical" {
		dimension = 1
	}
	before[dimension+2] = rect[dimension+2] * n.ratio
	after[dimension] += before[dimension+2]
	after[dimension+2] -= before[dimension+2]
	return object{"rect": rect, "split": object{"split_id": n.id, "direction": n.direction, "ratio": n.ratio, "before": n.before.view(before), "after": n.after.view(after)}}
}

type session struct {
	id, label, defaultLabel string
	windows                 []*window
	active                  *window
	revision                int
}

type window struct {
	id, label, layer string
	root             *layoutNode
	focused          *pane
}

func (s *session) openWindow(spec shellLayout, label string, focus bool) (*window, object) {
	if len(s.windows) >= maxSessionWindows {
		return nil, failure(409, "conflict", "session window limit reached")
	}
	if count := validateLayout(spec, 0); count == 0 || count > 64 {
		return nil, failure(400, "bad_request", "invalid terminal layout")
	}
	root, err := openLayout(spec)
	if err != nil {
		return nil, launchFailure(err)
	}
	w := &window{id: "window:" + uuid(), label: label, layer: "layer:" + uuid(), root: root, focused: root.blocks()[0]}
	if w.label == "" {
		w.label = w.defaultLabel()
	}
	s.windows = append(s.windows, w)
	if focus || s.active == nil {
		s.active = w
	}
	s.revision++
	return w, nil
}

func (w *window) defaultLabel() string { return "Window " + w.id[len(w.id)-8:] }

func (w *window) created(revision int) object {
	blocks, _ := w.root.ids()
	return object{"window_id": w.id, "block_ids": blocks, "revision": revision}
}

func (s *session) windowByID(id string) *window {
	for _, w := range s.windows {
		if w.id == id {
			return w
		}
	}
	return nil
}

func (s *session) node(id string) (*window, **layoutNode) {
	for _, w := range s.windows {
		if n := findNode(&w.root, id); n != nil {
			return w, n
		}
	}
	return nil, nil
}

func (s *session) block(id string) (*window, *pane) {
	w, n := s.node(id)
	if n == nil || (*n).block == nil {
		return nil, nil
	}
	return w, (*n).block
}

func (s *session) removeWindow(w *window) int {
	index := slices.Index(s.windows, w)
	s.windows = slices.Delete(s.windows, index, index+1)
	if s.active == w {
		s.active = nil
		if len(s.windows) != 0 {
			s.active = s.windows[min(index, len(s.windows)-1)]
		}
	}
	return index
}

func (s *session) close() {
	for _, w := range s.windows {
		w.root.visit(func(p *pane) { p.terminal.close() })
	}
}

func (s *session) summary() object { return object{"session_id": s.id, "label": s.label} }

func (s *session) view(host string) object {
	grid := [4]float64{0, 0, 1, 1}
	result := s.summary()
	windows := make([]object, 0, len(s.windows))
	for _, w := range s.windows {
		blocks := []object{}
		w.root.visit(func(p *pane) { blocks = append(blocks, p.info(host)) })
		layer := object{"layer_id": w.layer, "kind": "tiled", "bounds": grid, "layout": w.root.view(grid), "blocks": blocks}
		windows = append(windows, object{"window_id": w.id, "label": w.label, "focused_block_id": w.focused.id, "layers": []object{layer}})
	}
	if s.active != nil {
		result["active_window_id"] = s.active.id
	}
	result["windows"], result["revision"] = windows, s.revision
	return result
}

func (s *server) split(sess *session, windowID, anchorID, direction, side string, ratio *float64, spec shellLayout, focus bool) (object, object) {
	r, ok := ratioValue(ratio)
	if !ok || !splitDirection(direction) || (side != "before" && side != "after") || (anchorID != "" && windowID != "") {
		return nil, failure(400, "bad_request", "invalid split target, direction, side, or ratio")
	}
	var w *window
	var anchor **layoutNode
	if anchorID != "" {
		w, anchor = sess.node(anchorID)
	} else {
		w = sess.active
		if windowID != "" {
			w = sess.windowByID(windowID)
		}
		if w != nil {
			anchor = findNode(&w.root, w.focused.id)
		}
	}
	if anchor == nil {
		return nil, failure(404, "not_found", "split target not found")
	}
	count := validateLayout(spec, 0)
	if count == 0 {
		return nil, failure(400, "bad_request", "invalid terminal layout")
	}
	if count+len(w.root.blocks()) > 64 {
		return nil, failure(409, "conflict", "window pane limit reached")
	}
	node, err := openLayout(spec)
	if err != nil {
		return nil, launchFailure(err)
	}
	anchorID = (*anchor).key()
	parent := &layoutNode{id: "split:" + uuid(), direction: direction, ratio: r, before: *anchor, after: node}
	if side == "before" {
		parent.before, parent.after = parent.after, parent.before
	}
	*anchor = parent
	previous := sess.active
	if focus {
		sess.active, w.focused = w, node.blocks()[0]
	}
	sess.revision++
	s.activeWindowChanged(sess, previous)
	s.viewChanged(sess)
	blocks, splits := node.ids()
	return object{"anchor_id": anchorID, "block_ids": blocks, "split_ids": append([]string{parent.id}, splits...), "revision": sess.revision}, nil
}
