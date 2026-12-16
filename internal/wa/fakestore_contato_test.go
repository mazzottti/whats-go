package wa

import "whats-go/internal/model"

// Nota do contato no fakeStore (mesma regra do store real, sem SQL).

type fakeNote struct {
	model.ContactNote
	remote int64
}

func (s *fakeStore) ContactNote(chatJID string) (*model.ContactNote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.notes[chatJID]; n != nil && n.Text != "" {
		c := n.ContactNote
		return &c, nil
	}
	return nil, nil
}

func (s *fakeStore) putNote(chatJID, text string, ts int64, mark *int64) bool {
	if s.notes == nil {
		s.notes = map[string]*fakeNote{}
	}
	n := s.notes[chatJID]
	if n == nil {
		n = &fakeNote{ContactNote: model.ContactNote{ChatJID: chatJID}}
		s.notes[chatJID] = n
	}
	if mark != nil {
		n.remote = *mark
	}
	changed := n.Text != text
	if changed {
		n.Text, n.Updated, n.Hidden = text, ts, false
	}
	if n.Text == "" && n.remote == 0 {
		delete(s.notes, chatJID)
	}
	return changed
}

func (s *fakeStore) SetContactNote(chatJID, text string, ts int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putNote(chatJID, model.CleanContactNote(text), ts, nil), nil
}

func (s *fakeStore) HideContactNoteBar(chatJID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.notes[chatJID]; n != nil {
		n.Hidden = true
	}
	return nil
}

func (s *fakeStore) PutRemoteContactNote(chatJID, text string, deleted bool, ts, mark int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.notes[chatJID]; n != nil && n.remote == mark {
		return false, nil
	}
	if deleted {
		text = ""
	}
	return s.putNote(chatJID, model.CleanContactNote(text), ts, &mark), nil
}

func (s *fakeStore) ClearContactNotes() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = nil
	return nil
}
