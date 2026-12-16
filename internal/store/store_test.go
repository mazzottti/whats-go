package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"whats-go/internal/model"
)

const chatA = "5511999990001@s.whatsapp.net"
const chatB = "5511999990002@s.whatsapp.net"
const group = "1203630000000@g.us"

// newStore abre um banco em arquivo temporário (exercita WAL e o pool de leitura).
func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func msg(chat, id string, ts int64, text string) *model.Message {
	return &model.Message{ChatJID: chat, ID: id, SenderJID: chat, TS: ts, Type: model.TypeText, Text: text}
}

func ids(ms []model.Message) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.ID
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMemory(t *testing.T) {
	s, err := Open(":memory:")
	must(t, err)
	defer s.Close()
	_, err = s.PutMessage(msg(chatA, "x", 1, "oi"), true, true)
	must(t, err)
	c, err := s.Chat(chatA)
	must(t, err)
	if c == nil || c.Unread != 1 || c.LastPreview != "oi" {
		t.Fatalf("chat %+v", c)
	}
}

func TestReopenMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	must(t, err)
	must(t, s.SetSetting("k", "v"))
	must(t, s.Close())
	s, err = Open(path)
	must(t, err)
	defer s.Close()
	v, err := s.Setting("k")
	must(t, err)
	if v != "v" {
		t.Fatal(v)
	}
}

func TestPaginationTies(t *testing.T) {
	s := newStore(t)
	// 10 mensagens, ts empatados em pares: 100,100,101,101,...
	var all []string
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("m%02d", i)
		all = append(all, id)
		_, err := s.PutMessage(msg(chatA, id, int64(100+i/2), id), true, false)
		must(t, err)
	}
	// mensagem de outra conversa não pode aparecer
	_, err := s.PutMessage(msg(chatB, "other", 102, "x"), true, false)
	must(t, err)

	last, err := s.MessagesBefore(chatA, nil, 3)
	must(t, err)
	eq(t, ids(last), all[7:])

	// anda para trás com páginas de 3 e cursor no meio de um empate
	var got []string
	got = append(ids(last), got...)
	cur := &model.Cursor{TS: last[0].TS, Seq: last[0].Seq}
	for {
		page, err := s.MessagesBefore(chatA, cur, 3)
		must(t, err)
		if len(page) == 0 {
			break
		}
		got = append(ids(page), got...)
		cur = &model.Cursor{TS: page[0].TS, Seq: page[0].Seq}
	}
	eq(t, got, all)

	// para frente a partir da primeira
	first, err := s.MessagesBefore(chatA, &model.Cursor{TS: 100, Seq: last[0].Seq}, 100)
	must(t, err)
	after := model.Cursor{TS: first[0].TS, Seq: first[0].Seq}
	got = []string{first[0].ID}
	for {
		page, err := s.MessagesAfter(chatA, after, 4)
		must(t, err)
		if len(page) == 0 {
			break
		}
		got = append(got, ids(page)...)
		p := page[len(page)-1]
		after = model.Cursor{TS: p.TS, Seq: p.Seq}
	}
	eq(t, got, all)
}

func TestPutMessageIdempotent(t *testing.T) {
	s := newStore(t)
	m := msg(chatA, "a", 10, "primeira")
	ins, err := s.PutMessage(m, true, true)
	must(t, err)
	if !ins || m.Seq == 0 {
		t.Fatalf("ins=%v seq=%d", ins, m.Seq)
	}
	m2 := msg(chatA, "a", 20, "alterada")
	ins, err = s.PutMessage(m2, true, true)
	must(t, err)
	if ins || m2.Seq != m.Seq {
		t.Fatalf("duplicada: ins=%v seq=%d/%d", ins, m2.Seq, m.Seq)
	}
	got, err := s.Message(chatA, "a")
	must(t, err)
	if got.Text != "primeira" || got.TS != 10 {
		t.Fatalf("mensagem alterada: %+v", got)
	}
	c, _ := s.Chat(chatA)
	if c.Unread != 1 || c.LastTS != 10 {
		t.Fatalf("chat alterado: %+v", c)
	}
	if m, _ := s.Message(chatA, "nao-existe"); m != nil {
		t.Fatal("esperava nil")
	}
}

func TestBumpAndUnread(t *testing.T) {
	s := newStore(t)
	_, err := s.PutMessage(msg(group, "g1", 100, "nova"), true, true)
	must(t, err)
	c, err := s.Chat(group)
	must(t, err)
	if c == nil || !c.IsGroup || c.LastTS != 100 || c.LastPreview != "nova" || c.Unread != 1 {
		t.Fatalf("%+v", c)
	}
	// mais antiga: não muda last_*, mas soma não lida
	_, err = s.PutMessage(msg(group, "g0", 50, "velha"), true, true)
	must(t, err)
	c, _ = s.Chat(group)
	if c.LastPreview != "nova" || c.Unread != 2 {
		t.Fatalf("%+v", c)
	}
	// própria: não soma não lida
	mine := msg(group, "g2", 100, "minha")
	mine.FromMe = true
	mine.Status = model.StatusPending
	_, err = s.PutMessage(mine, true, true)
	must(t, err)
	c, _ = s.Chat(group)
	if c.LastPreview != "minha" || !c.LastFromMe || c.Unread != 2 {
		t.Fatalf("%+v", c)
	}
	// marcada como não lida manualmente (-1) vira 1
	must(t, s.SetUnread(group, -1))
	_, err = s.PutMessage(msg(group, "g3", 200, "x"), false, true)
	must(t, err)
	c, _ = s.Chat(group)
	if c.Unread != 1 || c.LastPreview != "minha" {
		t.Fatalf("%+v", c)
	}
	// sem bump nem unread: conversa não é criada
	_, err = s.PutMessage(msg(chatB, "b", 1, "x"), false, false)
	must(t, err)
	if c, _ := s.Chat(chatB); c != nil {
		t.Fatal("não devia criar conversa")
	}
	// mídia sem legenda gera prévia
	img := &model.Message{ChatJID: chatA, ID: "img", TS: 5, Type: model.TypeImage}
	_, err = s.PutMessage(img, true, false)
	must(t, err)
	c, _ = s.Chat(chatA)
	if c.LastPreview != "Foto" {
		t.Fatal(c.LastPreview)
	}
}

func TestSetStatus(t *testing.T) {
	s := newStore(t)
	m := msg(chatA, "s", 1, "x")
	m.FromMe = true
	_, err := s.PutMessage(m, true, false)
	must(t, err)
	steps := []struct {
		st   model.Status
		want bool
	}{
		{model.StatusSent, true},
		{model.StatusRead, true},
		{model.StatusDelivered, false}, // não rebaixa
		{model.StatusRead, false},      // igual
		{model.StatusPlayed, true},
		{model.StatusError, true},
		{model.StatusError, false},
		{model.StatusSent, true}, // reenvio após erro
	}
	for i, st := range steps {
		ch, err := s.SetStatus(chatA, "s", st.st)
		must(t, err)
		if ch != st.want {
			t.Fatalf("passo %d (%d): changed=%v", i, st.st, ch)
		}
	}
	got, _ := s.Message(chatA, "s")
	c, _ := s.Chat(chatA)
	if got.Status != model.StatusSent || c.LastStatus != model.StatusSent {
		t.Fatalf("msg=%d chat=%d", got.Status, c.LastStatus)
	}
	if ch, err := s.SetStatus(chatA, "nada", model.StatusRead); err != nil || ch {
		t.Fatal("inexistente")
	}
}

func TestReactions(t *testing.T) {
	s := newStore(t)
	_, err := s.PutMessage(msg(chatA, "r", 1, "x"), false, false)
	must(t, err)
	check := func(want string) {
		t.Helper()
		m, err := s.Message(chatA, "r")
		must(t, err)
		if got := fmt.Sprint(m.Reactions); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	must(t, s.SetReaction(chatA, "r", "u1", "👍"))
	must(t, s.SetReaction(chatA, "r", "u2", "❤️"))
	check("[{u1 👍} {u2 ❤️}]")
	must(t, s.SetReaction(chatA, "r", "u1", "😂"))
	check("[{u1 😂} {u2 ❤️}]")
	must(t, s.SetReaction(chatA, "r", "u1", ""))
	check("[{u2 ❤️}]")
	must(t, s.SetReaction(chatA, "r", "u2", ""))
	check("[]")
	must(t, s.SetReaction(chatA, "nada", "u1", "👍")) // inexistente: sem erro
}

func TestRecalcAndDelete(t *testing.T) {
	s := newStore(t)
	for i := 1; i <= 3; i++ {
		_, err := s.PutMessage(msg(chatA, fmt.Sprint(i), int64(i*10), fmt.Sprint("t", i)), true, false)
		must(t, err)
	}
	must(t, s.DeleteMessage(chatA, "3")) // era a última: recalcula
	c, _ := s.Chat(chatA)
	if c.LastPreview != "t2" || c.LastTS != 20 {
		t.Fatalf("%+v", c)
	}
	// histórico em lote não toca na conversa; RecalcChat ajusta
	must(t, s.PutMessages([]*model.Message{msg(chatA, "h", 99, "do histórico")}))
	c, _ = s.Chat(chatA)
	if c.LastPreview != "t2" {
		t.Fatal(c.LastPreview)
	}
	must(t, s.RecalcChat(chatA))
	c, _ = s.Chat(chatA)
	if c.LastPreview != "do histórico" || c.LastTS != 99 {
		t.Fatalf("%+v", c)
	}
	// edição da última atualiza a prévia
	m, _ := s.Message(chatA, "h")
	m.Text, m.Edited = "editada", true
	must(t, s.UpdateMessage(m))
	c, _ = s.Chat(chatA)
	m, _ = s.Message(chatA, "h")
	if c.LastPreview != "editada" || !m.Edited || m.Text != "editada" {
		t.Fatalf("%+v %+v", c, m)
	}
}

func TestPutMessagesBatch(t *testing.T) {
	s := newStore(t)
	const n = 5000
	ms := make([]*model.Message, n)
	for i := range ms {
		ms[i] = msg(chatA, fmt.Sprintf("h%05d", i), int64(1000+i), fmt.Sprintf("mensagem número %d", i))
		ms[i].Mentions = []string{chatB}
	}
	must(t, s.PutMessages(ms))
	must(t, s.PutMessages(ms[:10])) // duplicadas ignoradas
	if ms[n-1].Seq == 0 {
		t.Fatal("Seq não preenchido")
	}
	if c, _ := s.Chat(chatA); c != nil {
		t.Fatal("PutMessages não deve criar conversa")
	}
	var total int
	for cur := (*model.Cursor)(nil); ; {
		page, err := s.MessagesBefore(chatA, cur, 500)
		must(t, err)
		if len(page) == 0 {
			break
		}
		total += len(page)
		cur = &model.Cursor{TS: page[0].TS, Seq: page[0].Seq}
	}
	if total != n {
		t.Fatalf("total %d", total)
	}
	m, _ := s.Message(chatA, "h00042")
	if len(m.Mentions) != 1 || m.Mentions[0] != chatB {
		t.Fatalf("%+v", m.Mentions)
	}
}

func TestDeleteAndClearChat(t *testing.T) {
	s := newStore(t)
	for _, c := range []string{chatA, chatB} {
		for i := 0; i < 5; i++ {
			_, err := s.PutMessage(msg(c, fmt.Sprint(i), int64(i+1), "palavra"), true, true)
			must(t, err)
		}
	}
	must(t, s.ClearChat(chatA))
	c, _ := s.Chat(chatA)
	if c == nil || c.Unread != 0 || c.LastPreview != "" || c.LastTS != 5 {
		t.Fatalf("%+v", c)
	}
	if ms, _ := s.MessagesBefore(chatA, nil, 10); len(ms) != 0 {
		t.Fatal("mensagens restantes")
	}
	must(t, s.DeleteChat(chatB))
	if c, _ := s.Chat(chatB); c != nil {
		t.Fatal("conversa não apagada")
	}
	if ms, _ := s.MessagesBefore(chatB, nil, 10); len(ms) != 0 {
		t.Fatal("mensagens restantes")
	}
	if ms, _ := s.SearchMessages("palavra", "", 10); len(ms) != 0 {
		t.Fatalf("índice de busca desatualizado: %d", len(ms))
	}
}

func TestSearch(t *testing.T) {
	s := newStore(t)
	t.Logf("FTS5: %v", s.HasFTS())
	must(t, s.EnsureChat(chatA, "João Gonçalves", false))
	must(t, s.EnsureChat(chatB, "Maria", false))
	must(t, s.EnsureChat(group, "Família ÁÉ", true))
	must(t, s.SetChatFlags(group, nil, nil, ptr(true)))

	for q, want := range map[string]string{
		"joao":    chatA,
		"GONÇ":    chatA,
		"familia": group, // inclui arquivadas
		"0002":    chatB, // número
	} {
		cs, err := s.SearchChats(q)
		must(t, err)
		if len(cs) != 1 || cs[0].JID != want {
			t.Fatalf("%q: %+v", q, cs)
		}
	}
	if cs, _ := s.SearchChats("100%"); len(cs) != 0 {
		t.Fatal("curinga não escapado")
	}

	put := func(chat, id string, ts int64, text string) {
		_, err := s.PutMessage(msg(chat, id, ts, text), true, false)
		must(t, err)
	}
	put(chatA, "1", 1, "Vamos almoçar amanhã?")
	put(chatA, "2", 2, "nada a ver")
	put(chatB, "3", 3, "Almoçar hoje")
	put(chatB, "4", 4, `aspas "estranhas" e 100%`)

	ms, err := s.SearchMessages("almoçar", "", 10)
	must(t, err)
	eq(t, ids(ms), []string{"3", "1"}) // mais recentes primeiro
	ms, err = s.SearchMessages("almoçar", chatA, 10)
	must(t, err)
	eq(t, ids(ms), []string{"1"})
	ms, err = s.SearchMessages(`"estranhas"`, "", 10)
	must(t, err)
	eq(t, ids(ms), []string{"4"})

	// transcrição e edição entram na busca
	must(t, s.SetTranscript(chatA, "2", "áudio sobre futebol"))
	ms, _ = s.SearchMessages("futebol", "", 10)
	eq(t, ids(ms), []string{"2"})
	m, _ := s.Message(chatB, "3")
	m.Text = "jantar"
	must(t, s.UpdateMessage(m))
	ms, _ = s.SearchMessages("almoçar", "", 10)
	eq(t, ids(ms), []string{"1"})

	if s.HasFTS() {
		// sem acento e por prefixo só com FTS5
		ms, _ = s.SearchMessages("almoc", "", 10)
		eq(t, ids(ms), []string{"1"})
	}
}

func TestSettingsAndMisc(t *testing.T) {
	s := newStore(t)
	v, err := s.Setting("tema")
	must(t, err)
	if v != "" {
		t.Fatal(v)
	}
	must(t, s.SetSetting("tema", "escuro"))
	must(t, s.SetSetting("tema", "claro"))
	v, _ = s.Setting("tema")
	if v != "claro" {
		t.Fatal(v)
	}

	m := msg(chatA, "f", 1, "x")
	m.Thumb = []byte{1, 2, 3}
	_, err = s.PutMessage(m, true, false)
	must(t, err)
	must(t, s.SetStarred(chatA, "f", true))
	must(t, s.SetMediaPath(chatA, "f", "/cache/f.jpg"))
	st, err := s.Starred("", 10)
	must(t, err)
	if len(st) != 1 || st[0].MediaPath != "/cache/f.jpg" || len(st[0].Thumb) != 3 {
		t.Fatalf("%+v", st)
	}
	if in, err := s.Starred(chatA, 10); err != nil || len(in) != 1 {
		t.Fatalf("favoritas da conversa: %v %+v", err, in)
	}
	if out, err := s.Starred("outra-conversa@s.whatsapp.net", 10); err != nil || len(out) != 0 {
		t.Fatalf("favoritas de outra conversa: %v %+v", err, out)
	}
	must(t, s.ClearMediaPaths([]string{"/cache/f.jpg", "/outro"}))
	got, _ := s.Message(chatA, "f")
	if got.MediaPath != "" {
		t.Fatal(got.MediaPath)
	}
	must(t, s.SetChatAvatar(chatA, "/a.jpg"))
	must(t, s.SetChatName(chatA, "Fulano"))
	c, _ := s.Chat(chatA)
	if c.AvatarPath != "/a.jpg" || c.Name != "Fulano" {
		t.Fatalf("%+v", c)
	}
	if c, _ := s.Chat("nada"); c != nil {
		t.Fatal("esperava nil")
	}
}

func ptr[T any](v T) *T { return &v }

func TestChatsOrder(t *testing.T) {
	s := newStore(t)
	jids := []string{"a@s.whatsapp.net", "b@s.whatsapp.net", "c@s.whatsapp.net", "d@s.whatsapp.net", "e@s.whatsapp.net"}
	for i, j := range jids {
		_, err := s.PutMessage(msg(j, "1", int64(10*(i+1)), "x"), true, false)
		must(t, err)
	}
	must(t, s.SetChatFlags(jids[0], ptr(true), nil, nil))
	must(t, s.SetChatFlags(jids[2], ptr(true), ptr(int64(-1)), nil))
	must(t, s.SetChatFlags(jids[4], nil, nil, ptr(true)))

	cs, err := s.Chats(false)
	must(t, err)
	var got []string
	for _, c := range cs {
		got = append(got, c.JID)
	}
	eq(t, got, []string{jids[2], jids[0], jids[3], jids[1]})
	if cs[0].MutedUntil != -1 || !cs[0].Pinned {
		t.Fatalf("%+v", cs[0])
	}
	arch, err := s.Chats(true)
	must(t, err)
	if len(arch) != 1 || arch[0].JID != jids[4] || !arch[0].Archived {
		t.Fatalf("%+v", arch)
	}
	// ponteiros nulos não alteram nada
	must(t, s.SetChatFlags(jids[2], nil, nil, nil))
	c, _ := s.Chat(jids[2])
	if !c.Pinned || c.MutedUntil != -1 {
		t.Fatalf("%+v", c)
	}
}

func TestConcurrent(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(2)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_, err := s.PutMessage(msg(chatA, fmt.Sprintf("w%d-%d", w, i), int64(i), "x"), true, true)
				if err != nil {
					t.Error(err)
					return
				}
			}
		}(w)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if _, err := s.MessagesBefore(chatA, nil, 50); err != nil {
					t.Error(err)
					return
				}
				if _, err := s.Chats(false); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	c, _ := s.Chat(chatA)
	if c.Unread != 800 {
		t.Fatal(c.Unread)
	}
}

func TestStickers(t *testing.T) {
	s := newStore(t)
	for i, id := range []string{"a", "b", "c"} {
		m := msg("c1@s.whatsapp.net", id, int64(100+i), "")
		if id != "b" {
			m.Type = model.TypeSticker
			m.MediaPath = "/cache/" + id + ".webp"
		}
		_, err := s.PutMessage(m, true, false)
		must(t, err)
	}
	ms, err := s.StickerMessages(10)
	must(t, err)
	eq(t, ids(ms), []string{"c", "a"})

	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k1", TS: 5, ChatJID: "c1@s.whatsapp.net", MsgID: "a",
		Path: "/cache/a.webp", Animated: true, Meta: []byte(`{"x":1}`)}))
	must(t, s.PutFavoriteSticker(&model.Sticker{Key: "k2", TS: 9, Phone: true}))
	fs, err := s.FavoriteStickers(10)
	must(t, err)
	if len(fs) != 2 || fs[0].Key != "k2" || fs[1].Key != "k1" || !fs[1].Animated || !fs[0].Phone || string(fs[1].Meta) != `{"x":1}` {
		t.Fatalf("favoritas %+v", fs)
	}
	// limpeza do cache zera o caminho também nas favoritas
	must(t, s.ClearMediaPaths([]string{"/cache/a.webp"}))
	f, err := s.FavoriteSticker("k1")
	must(t, err)
	if f == nil || f.Path != "" {
		t.Fatalf("caminho não zerado: %+v", f)
	}
	must(t, s.SetFavoriteStickerPath("k1", "/novo.webp"))
	f, _ = s.FavoriteSticker("k1")
	if f.Path != "/novo.webp" {
		t.Fatal(f.Path)
	}
	must(t, s.DeleteFavoriteSticker("k1"))
	if f, _ := s.FavoriteSticker("k1"); f != nil {
		t.Fatal("não apagou")
	}
}
