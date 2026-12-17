package main

import (
	"slices"
	"time"
)

type heldClose struct {
	client   *client
	session  *session
	timer    *time.Timer
	deadline time.Time
	restore  func() object
	discard  func()
}

// Undo history and the layout are both protected by server.mu.
func (s *server) hold(c *client, sess *session, seconds int, restore func() object, discard func()) {
	span := time.Duration(min(seconds, 600)) * time.Second
	item := &heldClose{client: c, session: sess, deadline: time.Now().Add(span), restore: restore, discard: discard}
	s.undo = append(s.undo, item)
	item.timer = time.AfterFunc(span, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.discardUndos(func(candidate *heldClose) bool { return candidate == item })
	})
}

func (s *server) discardUndos(match func(*heldClose) bool) {
	removed := []*heldClose{}
	s.undo = slices.DeleteFunc(s.undo, func(item *heldClose) bool {
		if !match(item) {
			return false
		}
		item.timer.Stop()
		removed = append(removed, item)
		return true
	})
	for _, item := range removed {
		item.discard()
	}
}

func (s *server) undoClose(c *client) (object, object) {
	for i := len(s.undo) - 1; i >= 0; i-- {
		item := s.undo[i]
		if item.client != c {
			continue
		}
		item.timer.Stop()
		s.undo = slices.Delete(s.undo, i, i+1)
		if time.Now().Before(item.deadline) {
			if restored := item.restore(); restored != nil {
				return restored, nil
			}
		}
		item.discard()
		i = min(i, len(s.undo))
	}
	return nil, failure(404, "not_found", "nothing to reopen")
}

func (s *server) revokeTickets(sess *session, c *client, p *pane) {
	for key, ticket := range s.tickets {
		if (sess == nil || ticket.session == sess) && (c == nil || ticket.owner == c) && (p == nil || ticket.pane == p) {
			delete(s.tickets, key)
		}
	}
}

func (s *server) hidePane(sess *session, p *pane) {
	close(p.hidden)
	s.revokeTickets(sess, nil, p)
}

func (s *server) finishPane(sess *session, p *pane) {
	p.terminal.close()
	if s.sessions[sess.id] == sess {
		s.emit(sess.id, "block_closed", object{"block_id": p.id, "reason": "request"}, true)
	}
}

func (s *server) closeWindow(c *client, sess *session, w *window, seconds int) object {
	previous := sess.active
	index := sess.removeWindow(w)
	w.root.visit(func(p *pane) { s.hidePane(sess, p) })
	discard := func() { w.root.visit(func(p *pane) { s.finishPane(sess, p) }) }
	if seconds > 0 && c.attached[sess.id] {
		s.hold(c, sess, seconds, func() object {
			if s.sessions[sess.id] != sess || !c.attached[sess.id] || len(sess.windows) >= maxSessionWindows {
				return nil
			}
			previous := sess.active
			w.root.visit(func(p *pane) { p.hidden = make(chan struct{}) })
			sess.windows = slices.Insert(sess.windows, min(index, len(sess.windows)), w)
			sess.active = w
			sess.revision++
			s.emit(sess.id, "window_created", object{"window_id": w.id, "label": w.label}, true)
			s.activeWindowChanged(sess, previous)
			s.viewChanged(sess)
			return object{"session_id": sess.id, "window_id": w.id, "block_id": w.focused.id}
		}, discard)
	} else {
		discard()
	}
	sess.revision++
	s.emit(sess.id, "window_closed", object{"window_id": w.id}, true)
	s.activeWindowChanged(sess, previous)
	s.viewChanged(sess)
	return object{"revision": sess.revision}
}

func (s *server) closeBlock(c *client, sess *session, w *window, p *pane, seconds int) object {
	if w.root.block != nil {
		return s.closeWindow(c, sess, w, seconds)
	}
	removed, _ := removePane(&w.root, p.id)
	s.hidePane(sess, p)
	if w.focused == p {
		w.focused = w.root.blocks()[0]
	}
	discard := func() { s.finishPane(sess, p) }
	if seconds > 0 && c.attached[sess.id] {
		s.hold(c, sess, seconds, func() object {
			if s.sessions[sess.id] != sess || !c.attached[sess.id] || sess.windowByID(w.id) != w || len(w.root.blocks()) >= 64 {
				return nil
			}
			sibling := findNode(&w.root, removed.sibling)
			if sibling == nil {
				sibling = findNode(&w.root, w.focused.id)
			}
			focus := &layoutNode{block: p}
			restored := removed.branch
			restored.before, restored.after = focus, *sibling
			if !removed.before {
				restored.before, restored.after = restored.after, restored.before
			}
			*sibling = &restored
			p.hidden = make(chan struct{})
			previous := sess.active
			sess.active, w.focused = w, p
			sess.revision++
			s.activeWindowChanged(sess, previous)
			s.viewChanged(sess)
			return object{"session_id": sess.id, "window_id": w.id, "block_id": p.id}
		}, discard)
	} else {
		discard()
	}
	sess.revision++
	s.viewChanged(sess)
	return object{"revision": sess.revision}
}

func (s *server) destroySession(c *client, sess *session, seconds int) {
	hold := seconds > 0 && c.attached[sess.id] && sess.active != nil
	delete(s.sessions, sess.id)
	for _, w := range sess.windows {
		w.root.visit(func(p *pane) { s.hidePane(sess, p) })
	}
	s.revokeTickets(sess, nil, nil)
	for _, peer := range s.resume {
		delete(peer.attached, sess.id)
	}
	delete(c.attached, sess.id)
	s.discardUndos(func(item *heldClose) bool { return item.session == sess })
	if hold {
		s.hold(c, sess, seconds, func() object {
			if len(s.sessions) >= 64 {
				return nil
			}
			for _, w := range sess.windows {
				w.root.visit(func(p *pane) { p.hidden = make(chan struct{}) })
			}
			s.sessions[sess.id] = sess
			s.emit(sess.id, "session_created", object{"session": sess.summary()}, false)
			return object{"session_id": sess.id, "window_id": sess.active.id, "block_id": sess.active.focused.id}
		}, sess.close)
	} else {
		sess.close()
	}
	s.emit(sess.id, "session_destroyed", object{"session_id": sess.id}, false)
}
