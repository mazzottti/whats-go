package wa

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"whats-go/internal/model"
)

// fakeStore é um model.Store em memória, só para testes.
type fakeStore struct {
	mu    sync.Mutex
	chats map[string]*model.Chat
	msgs  map[string]*model.Message // chave chat|id
	seq   int64
	set   map[string]string
	favs  map[string]*model.Sticker
	phone map[string]*model.Sticker
	// keepDir: pasta permanente falsa das favoritas ("" = como o banco na memória)
	keepDir string
	notes   map[string]*fakeNote // nota do contato (fakestore_contato_test.go)
}

var _ model.Store = (*fakeStore)(nil)

func newFakeStore() *fakeStore {
	return &fakeStore{chats: map[string]*model.Chat{}, msgs: map[string]*model.Message{}, set: map[string]string{}}
}

func key(chat, id string) string { return chat + "|" + id }

func cp(m *model.Message) *model.Message { c := *m; return &c }

func (s *fakeStore) Close() error { return nil }

func (s *fakeStore) Chats(archived bool) ([]model.Chat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Chat
	for _, c := range s.chats {
		if c.Archived == archived {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].LastTS > out[b].LastTS })
	return out, nil
}

func (s *fakeStore) Chat(jid string) (*model.Chat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.chats[jid]; ok {
		cc := *c
		return &cc, nil
	}
	return nil, nil
}

func (s *fakeStore) ensure(jid string, isGroup bool) *model.Chat {
	c, ok := s.chats[jid]
	if !ok {
		c = &model.Chat{JID: jid, IsGroup: isGroup}
		s.chats[jid] = c
	}
	return c
}

func (s *fakeStore) EnsureChat(jid, name string, isGroup bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.ensure(jid, isGroup)
	if name != "" {
		c.Name = name
	}
	return nil
}

func (s *fakeStore) SetChatName(jid, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.chats[jid]; ok {
		c.Name = name
	}
	return nil
}

func (s *fakeStore) SetChatFlags(jid string, pinned *bool, mutedUntil *int64, archived *bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.chats[jid]
	if !ok {
		return nil
	}
	if pinned != nil {
		c.Pinned = *pinned
	}
	if mutedUntil != nil {
		c.MutedUntil = *mutedUntil
	}
	if archived != nil {
		c.Archived = *archived
	}
	return nil
}

func (s *fakeStore) SetChatAvatar(jid, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.chats[jid]; ok {
		c.AvatarPath = path
	}
	return nil
}

func (s *fakeStore) SetUnread(jid string, n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.chats[jid]; ok {
		c.Unread = n
	}
	return nil
}

func (s *fakeStore) DeleteChat(jid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.chats, jid)
	for k := range s.msgs {
		if strings.HasPrefix(k, jid+"|") {
			delete(s.msgs, k)
		}
	}
	return nil
}

func (s *fakeStore) ClearChat(jid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.msgs {
		if strings.HasPrefix(k, jid+"|") {
			delete(s.msgs, k)
		}
	}
	return nil
}

func (s *fakeStore) SearchChats(q string) ([]model.Chat, error) { return nil, nil }

func (s *fakeStore) PutMessage(m *model.Message, bumpChat, incUnread bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(m.ChatJID, m.ID)
	if _, ok := s.msgs[k]; ok {
		return false, nil
	}
	s.seq++
	m.Seq = s.seq
	s.msgs[k] = cp(m)
	if bumpChat {
		c := s.ensure(m.ChatJID, strings.HasSuffix(m.ChatJID, "@g.us"))
		if m.TS >= c.LastTS {
			c.LastTS, c.LastPreview, c.LastFromMe, c.LastStatus = m.TS, previewText(m), m.FromMe, m.Status
		}
		if incUnread && c.Unread >= 0 {
			c.Unread++
		}
	}
	return true, nil
}

func (s *fakeStore) PutMessages(ms []*model.Message) error {
	for _, m := range ms {
		if _, err := s.PutMessage(m, false, false); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeStore) RecalcChat(jid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.chats[jid]
	if !ok {
		return nil
	}
	var last *model.Message
	for k, m := range s.msgs {
		if strings.HasPrefix(k, jid+"|") && (last == nil || m.TS > last.TS) {
			last = m
		}
	}
	if last != nil {
		c.LastTS, c.LastPreview, c.LastFromMe, c.LastStatus = last.TS, previewText(last), last.FromMe, last.Status
	}
	return nil
}

func (s *fakeStore) Message(chatJID, id string) (*model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.msgs[key(chatJID, id)]; ok {
		return cp(m), nil
	}
	return nil, nil
}

func (s *fakeStore) chatMsgs(chatJID string) []model.Message {
	var out []model.Message
	for k, m := range s.msgs {
		if strings.HasPrefix(k, chatJID+"|") {
			out = append(out, *m)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].TS != out[b].TS {
			return out[a].TS < out[b].TS
		}
		return out[a].Seq < out[b].Seq
	})
	return out
}

func (s *fakeStore) MessagesBefore(chatJID string, before *model.Cursor, limit int) ([]model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.chatMsgs(chatJID)
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, nil
}

func (s *fakeStore) MessagesAfter(chatJID string, after model.Cursor, limit int) ([]model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Message
	for _, m := range s.chatMsgs(chatJID) {
		if m.TS > after.TS || (m.TS == after.TS && m.Seq > after.Seq) {
			out = append(out, m)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

func (s *fakeStore) FirstUnread(chatJID string, unread int) (*model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if unread <= 0 {
		return nil, nil
	}
	var last *model.Message
	all := s.chatMsgs(chatJID)
	for i := len(all) - 1; i >= 0; i-- {
		if m := all[i]; !m.FromMe && countsAsUnread(&m) {
			last = &m
			if unread--; unread == 0 {
				break
			}
		}
	}
	return last, nil
}

func (s *fakeStore) UpdateMessage(m *model.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(m.ChatJID, m.ID)
	if old, ok := s.msgs[k]; ok {
		n := cp(m)
		n.Seq = old.Seq
		s.msgs[k] = n
	}
	return nil
}

func (s *fakeStore) SetStatus(chatJID, id string, st model.Status) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.msgs[key(chatJID, id)]
	if !ok || (st <= m.Status && st != model.StatusError) {
		return false, nil
	}
	m.Status = st
	return true, nil
}

func (s *fakeStore) update(chatJID, id string, fn func(m *model.Message)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.msgs[key(chatJID, id)]; ok {
		fn(m)
	}
	return nil
}

func (s *fakeStore) SetMediaPath(chatJID, id, path string) error {
	return s.update(chatJID, id, func(m *model.Message) { m.MediaPath = path })
}

func (s *fakeStore) SetTranscript(chatJID, id, text string) error {
	return s.update(chatJID, id, func(m *model.Message) { m.Transcript = text })
}

func (s *fakeStore) SetStarred(chatJID, id string, starred bool) error {
	return s.update(chatJID, id, func(m *model.Message) { m.Starred = starred })
}

func (s *fakeStore) SetReaction(chatJID, id, senderJID, emoji string) error {
	return s.update(chatJID, id, func(m *model.Message) {
		out := m.Reactions[:0:0]
		for _, r := range m.Reactions {
			if r.SenderJID != senderJID {
				out = append(out, r)
			}
		}
		if emoji != "" {
			out = append(out, model.Reaction{SenderJID: senderJID, Emoji: emoji})
		}
		m.Reactions = out
	})
}

func (s *fakeStore) DeleteMessage(chatJID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.msgs, key(chatJID, id))
	return nil
}

func (s *fakeStore) Starred(chatJID string, limit int) ([]model.Message, error) { return nil, nil }
func (s *fakeStore) SearchMessages(q, chatJID string, limit int) ([]model.Message, error) {
	return nil, nil
}
func (s *fakeStore) ClearMediaPaths(paths []string) error { return nil }

func (s *fakeStore) Setting(k string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set[k], nil
}

func (s *fakeStore) SetSetting(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set[k] = v
	return nil
}

// --- figurinhas ---

func (s *fakeStore) StickerMessages(limit int) ([]model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Message
	for _, m := range s.msgs {
		if m.Type == model.TypeSticker {
			out = append(out, *m)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].TS > out[b].TS })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) FavoriteStickers(limit int) ([]model.Sticker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Sticker
	for _, f := range s.favs {
		out = append(out, *f)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].TS > out[b].TS })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) FavoriteSticker(key string) (*model.Sticker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.favs[key]; ok {
		c := *f
		return &c, nil
	}
	return nil, nil
}

func (s *fakeStore) PutFavoriteSticker(f *model.Sticker) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.favs == nil {
		s.favs = map[string]*model.Sticker{}
	}
	c := *f
	s.favs[f.Key] = &c
	return nil
}

func (s *fakeStore) DeleteFavoriteSticker(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.favs[key]; ok && s.keepDir != "" && filepath.Dir(f.Path) == s.keepDir {
		_ = os.Remove(f.Path)
	}
	delete(s.favs, key)
	return nil
}

func (s *fakeStore) StickerRefs(fromMe bool, fn func(model.StickerRef) bool) error {
	s.mu.Lock()
	var out []model.StickerRef
	for _, m := range s.msgs {
		if m.Type == model.TypeSticker && m.FromMe == fromMe {
			out = append(out, model.StickerRef{ChatJID: m.ChatJID, ID: m.ID, TS: m.TS, Meta: m.MediaMeta, Path: m.MediaPath})
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(a, b int) bool { return out[a].TS > out[b].TS })
	for _, r := range out {
		if !fn(r) {
			break
		}
	}
	return nil
}

func (s *fakeStore) KeepFavoriteStickerFile(key, src string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.favs[key]
	if !ok {
		return "", errors.New("não é favorita")
	}
	if s.keepDir == "" {
		return "", errors.New("sem pasta")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(s.keepDir, sanitize(key)+".webp")
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", err
	}
	f.Path = dst
	return dst, nil
}

func (s *fakeStore) MigrateFavoriteStickerFiles() (int, error) {
	s.mu.Lock()
	var todo []*model.Sticker
	for _, f := range s.favs {
		if f.Path != "" && filepath.Dir(f.Path) != s.keepDir {
			todo = append(todo, f)
		}
	}
	s.mu.Unlock()
	n := 0
	for _, f := range todo {
		if _, err := s.KeepFavoriteStickerFile(f.Key, f.Path); err == nil {
			n++
		}
	}
	return n, nil
}

func (s *fakeStore) PutPhoneStickers(ss []model.Sticker) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phone == nil {
		s.phone = map[string]*model.Sticker{}
	}
	for _, x := range ss {
		c := x
		c.Phone = true
		s.phone[x.Key] = &c
	}
	return nil
}

func (s *fakeStore) PhoneStickers(limit int) ([]model.Sticker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Sticker
	for _, f := range s.phone {
		out = append(out, *f)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].TS > out[b].TS })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) PhoneSticker(key string) (*model.Sticker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.phone[key]; ok {
		c := *f
		return &c, nil
	}
	return nil, nil
}

func (s *fakeStore) ClearStickers() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.favs, s.phone = nil, nil
	if s.keepDir != "" {
		ents, _ := os.ReadDir(s.keepDir)
		for _, e := range ents {
			_ = os.Remove(filepath.Join(s.keepDir, e.Name()))
		}
	}
	return nil
}

func (s *fakeStore) SetFavoriteStickerPath(key, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.favs[key]; ok {
		f.Path = path
	}
	return nil
}

func (s *fakeStore) Tasks() ([]model.Task, error) { return nil, nil }
func (s *fakeStore) PutTask(t *model.Task) error  { return nil }
func (s *fakeStore) DeleteTask(id int64) error    { return nil }

func (s *fakeStore) TaskNotes(taskID int64) ([]model.TaskNote, error) { return nil, nil }
func (s *fakeStore) AddTaskNote(n *model.TaskNote) error              { return nil }
func (f *fakeStore) SetTaskNoteText(int64, string) error              { return nil }
func (s *fakeStore) DeleteTaskNote(id int64) error                    { return nil }
