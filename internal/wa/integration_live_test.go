package wa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
	"whats-go/internal/store"
)

var tinyJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{1}, 300)...)

func mediaFields() (mk []byte, sha []byte) {
	return bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{9}, 32)
}

// liveScript devolve o roteiro de mensagens ao vivo de todos os tipos (base = horário da primeira).
func liveScript(base time.Time) []any {
	mk, sha := mediaFields()
	ts := func(i int) time.Time { return base.Add(time.Duration(i) * time.Second) }
	ana := func(i int, id string, m *waE2E.Message, o ...msgOpt) *events.Message {
		return live(tAna, tAna, id, ts(i), m, append([]msgOpt{withPush("Aninha")}, o...)...)
	}
	quoted := &waE2E.ContextInfo{StanzaID: proto.String("A1"), Participant: proto.String(tAna.String()),
		QuotedMessage: txt("oi")}
	pollSecret := bytes.Repeat([]byte{3}, 32)
	evs := []any{
		ana(0, "A1", txt("oi")),
		ana(1, "A2", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("foto"), Mimetype: proto.String("image/jpeg"),
			Width: proto.Uint32(640), Height: proto.Uint32(480), JPEGThumbnail: tinyJPEG, FileLength: proto.Uint64(12345),
			MediaKey: mk, FileSHA256: sha, FileEncSHA256: sha, DirectPath: proto.String("/v/t62/x"), ContextInfo: quoted}}),
		ana(2, "A3", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), Seconds: proto.Uint32(12),
			Width: proto.Uint32(320), Height: proto.Uint32(240), JPEGThumbnail: tinyJPEG, MediaKey: mk, DirectPath: proto.String("/v/a")}}),
		ana(3, "A4", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), GifPlayback: proto.Bool(true),
			Width: proto.Uint32(200), Height: proto.Uint32(200), MediaKey: mk, DirectPath: proto.String("/v/g")}}),
		ana(4, "A5", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus"), PTT: proto.Bool(true),
			Seconds: proto.Uint32(7), Waveform: bytes.Repeat([]byte{50}, 64), MediaKey: mk, DirectPath: proto.String("/v/p")}}),
		ana(5, "A6", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/mpeg"), Seconds: proto.Uint32(185),
			MediaKey: mk, DirectPath: proto.String("/v/m")}}),
		ana(6, "A7", &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			FileName: proto.String("relatorio.pdf"), Mimetype: proto.String("application/pdf"), Caption: proto.String("segue"),
			FileLength: proto.Uint64(40960), MediaKey: mk, DirectPath: proto.String("/v/d")}}}}),
		ana(7, "A8", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp"), IsAnimated: proto.Bool(true),
			Width: proto.Uint32(512), Height: proto.Uint32(512), MediaKey: mk, DirectPath: proto.String("/v/s")}}),
		ana(8, "A9", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(-23.5),
			DegreesLongitude: proto.Float64(-46.6), Name: proto.String("Paulista"), Address: proto.String("Av. Paulista")}}),
		ana(9, "A10", &waE2E.Message{LiveLocationMessage: &waE2E.LiveLocationMessage{DegreesLatitude: proto.Float64(1), DegreesLongitude: proto.Float64(2)}}),
		ana(10, "A11", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Zé"), Vcard: proto.String("BEGIN:VCARD\nFN:Zé\nEND:VCARD")}}),
		ana(11, "A12", &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{Contacts: []*waE2E.ContactMessage{
			{DisplayName: proto.String("X"), Vcard: proto.String("v1")}, {DisplayName: proto.String("Y"), Vcard: proto.String("v2")}}}}),
		ana(12, "A13", &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("Pizza?"),
			Options:                []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("Sim")}, {OptionName: proto.String("Não")}},
			SelectableOptionsCount: proto.Uint32(1)},
			MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: pollSecret}}),
		ana(13, "A14", &waE2E.Message{CallLogMesssage: &waE2E.CallLogMessage{IsVideo: proto.Bool(true), CallOutcome: waE2E.CallLogMessage_MISSED.Enum()}}),
		ana(14, "A15", &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{GroupName: proto.String("Família"), Caption: proto.String("entra aí")}}),
		ana(15, "A16", &waE2E.Message{EventMessage: &waE2E.EventMessage{Name: proto.String("Churrasco")}}),
		ana(16, "A17", &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("menu")}}),
		ana(17, "A18", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: txt("some em 7 dias")}}),
		ana(18, "A19", &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			Mimetype: proto.String("image/jpeg"), ViewOnce: proto.Bool(true), MediaKey: mk, DirectPath: proto.String("/v/vo")}}}}),
		ana(19, "A20", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(),
			EphemeralExpiration: proto.Uint32(604800)}}),
		ana(20, "A21", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("olha https://exemplo.com"),
			MatchedText: proto.String("https://exemplo.com"), Title: proto.String("Exemplo"), JPEGThumbnail: tinyJPEG}}),
		ana(21, "A22", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("encaminhada"),
			ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(2)}}}),

		// enviada pelo celular (DeviceSent) para o Beto, e resposta dele
		live(tBeto, tMe, "B1", ts(22), &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{
			DestinationJID: proto.String(tBeto.String()), Message: txt("do celular")}}),
		live(tBeto, tBeto, "B2", ts(23), &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("respondendo"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("B1"), Participant: proto.String(tMe.String()), QuotedMessage: txt("do celular")}}},
			withPush("Beto")),

		// grupo: remetentes por número, por LID com e sem SenderAlt, LID desconhecido, eu
		live(tGroup, tBeto, "G1", ts(24), &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@5511988887777 bom dia"),
			ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{tAna.String()}}}}, withPush("Beto")),
		live(tGroup, itCarlaL, "G2", ts(25), txt("oi gente"), withSenderAlt(itCarla), withPush("Carlinha")),
		live(tGroup, itCarlaL, "G3", ts(26), txt("sem alt"), withPush("Carlinha")),
		live(tGroup, itDaniL, "G4", ts(27), txt("sou nova"), withPush("Dani")),
		live(tGroup, itMeLID, "G5", ts(28), txt("eu no grupo")),

		// conversa individual endereçada por LID (com e sem SenderAlt)
		live(itCarlaL, itCarlaL, "C1", ts(29), txt("oi, é a Carla"), withSenderAlt(itCarla), withPush("Carlinha")),
		live(itCarlaL, itCarlaL, "C2", ts(30), txt("de novo"), withPush("Carlinha")),
		// número desconhecido
		live(itUnknown, itUnknown, "U1", ts(31), txt("quem é?"), withPush("Fulano")),

		// lixo que não pode virar conversa
		live(types.StatusBroadcastJID, tAna, "S1", ts(32), txt("status")),
		live(itNews, itNews, "N1", ts(33), txt("canal")),
		live(itBcast, tMe, "L1", ts(34), txt("lista")),
		live(tMe, tMe, "P1", ts(35), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_APP_STATE_SYNC_KEY_SHARE.Enum()}},
			withCategory("peer")),
		live(tAna, tAna, "K1", ts(36), &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: proto.String("x")}}),
	}
	return evs
}

// actionScript: reações, edições, revogações e votos sobre o roteiro acima.
func (e *itEnv) actionScript(base time.Time) []any {
	ts := func(i int) time.Time { return base.Add(time.Duration(100+i) * time.Second) }
	react := func(from types.JID, id, target, emoji string, fromMe bool) *events.Message {
		return live(tAna, from, id, ts(0), &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key: mkey(tAna, target, fromMe, types.EmptyJID), Text: proto.String(emoji)}})
	}
	edit := func(chat, from types.JID, id, target string, part types.JID, text string) *events.Message {
		return live(chat, from, id, ts(1), &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey(chat, target, false, part), EditedMessage: txt(text)}}}})
	}
	revoke := func(chat, from types.JID, id, target string, part types.JID) *events.Message {
		return live(chat, from, id, ts(2), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey(chat, target, false, part)}})
	}
	// voto cifrado da Ana na enquete A13 (o segredo da enquete é gravado como a whatsmeow faria)
	pollSecret := bytes.Repeat([]byte{3}, 32)
	e.putSecret(tAna, tAna, "A13", pollSecret)
	plain, _ := proto.Marshal(&waE2E.PollVoteMessage{SelectedOptions: whatsmeow.HashPollOptions([]string{"Sim"})})
	ct, iv, err := e.c.wa().DangerousInternals().EncryptMsgSecret(context.Background(), tAna, tAna, tAna, "A13", whatsmeow.EncSecretPollVote, plain)
	must(e.t, err)
	vote := live(tAna, tAna, "V1", ts(3), &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: mkey(tAna, "A13", false, types.EmptyJID), Vote: &waE2E.PollEncValue{EncPayload: ct, EncIV: iv}}})
	// meu voto (do celular): "Não"
	plain2, _ := proto.Marshal(&waE2E.PollVoteMessage{SelectedOptions: whatsmeow.HashPollOptions([]string{"Não"})})
	ct2, iv2, err := e.c.wa().DangerousInternals().EncryptMsgSecret(context.Background(), tMe, tAna, tAna, "A13", whatsmeow.EncSecretPollVote, plain2)
	must(e.t, err)
	vote2 := live(tAna, tMe, "V2", ts(4), &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: mkey(tAna, "A13", false, types.EmptyJID), Vote: &waE2E.PollEncValue{EncPayload: ct2, EncIV: iv2}}})
	// reação cifrada da Ana na foto A2
	e.putSecret(tAna, tAna, "A2", bytes.Repeat([]byte{4}, 32))
	rplain, _ := proto.Marshal(&waE2E.ReactionMessage{Key: mkey(tAna, "A2", false, types.EmptyJID), Text: proto.String("🔥")})
	ct3, iv3, err := e.c.wa().DangerousInternals().EncryptMsgSecret(context.Background(), tAna, tAna, tAna, "A2", whatsmeow.EncSecretReaction, rplain)
	must(e.t, err)
	encReact := live(tAna, tAna, "ER1", ts(5), &waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{
		TargetMessageKey: mkey(tAna, "A2", false, types.EmptyJID), EncPayload: ct3, EncIV: iv3}})
	return []any{
		react(tAna, "R1", "A1", "👍", false),
		react(tAna, "R2", "A1", "❤️", false), // troca a reação
		react(tMe, "R3", "A1", "😂", false),   // minha, do celular
		react(tAna, "R4", "A6", "👍", false),
		react(tAna, "R5", "A6", "", false), // remove
		edit(tAna, tAna, "E1", "A1", types.EmptyJID, "oi (editado)"),
		edit(tGroup, tBeto, "E2", "G2", itCarla, "Beto não pode editar a da Carla"),
		edit(tGroup, itCarlaL, "E3", "G2", itCarlaL, "oi gente (editado)"),
		revoke(tAna, tAna, "X1", "A3", types.EmptyJID),
		revoke(tBeto, tBeto, "X2", "B2", types.EmptyJID),         // a última da conversa
		revoke(tGroup, tBeto, "X3", "G2", itCarla),               // admin apagando a da Carla: aceito (grupo)
		edit(tAna, tAna, "E4", "NAOEXISTE", types.EmptyJID, "x"), // alvo inexistente: nada
		vote, vote2, encReact,
	}
}

func TestITLiveMessages(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	e.inject(&events.Connected{})
	e.inject(liveScript(base)...)
	e.inject(e.actionScript(base)...)

	// --- conversas: exatamente estas, sem lixo ---
	chats := e.allChats()
	want := map[string]bool{tAna.String(): true, tBeto.String(): true, tGroup.String(): true, itCarla.String(): true, itUnknown.String(): true}
	for jid := range chats {
		if !want[jid] {
			t.Errorf("conversa inesperada: %s %+v", jid, chats[jid])
		}
	}
	for jid := range want {
		if _, ok := chats[jid]; !ok {
			t.Errorf("faltou a conversa %s", jid)
		}
	}
	for _, ch := range chats {
		checkChatSummary(t, e.st, ch)
	}

	// --- nomes ---
	if n := chats[tAna.String()].Name; n != "Ana Souza" {
		t.Errorf("nome da Ana: %q", n)
	}
	if n := chats[tBeto.String()].Name; n != "Beto" {
		t.Errorf("nome do Beto: %q", n)
	}
	if n := chats[itCarla.String()].Name; n != "Carlinha" {
		t.Errorf("nome da Carla (LID→número): %q", n)
	}
	if n := chats[tGroup.String()].Name; n != "Grupo" && n != "" {
		t.Errorf("grupo sem assunto conhecido: %q", n)
	}

	// --- não lidas: tudo que a Ana mandou e conta (sem sistema/revogada/ação) ---
	ana := walkBack(t, e.st, tAna.String(), 7)
	nUnread := 0
	for _, m := range ana {
		if !m.FromMe && m.Type != model.TypeSystem && m.Type != model.TypeRevoked {
			nUnread++
		}
	}
	// A3 foi revogada depois de contada: o contador não volta (como no WhatsApp)
	if got := chats[tAna.String()].Unread; got != nUnread+1 {
		t.Errorf("não lidas da Ana: %d, esperado %d", got, nUnread+1)
	}
	if got := chats[tBeto.String()].Unread; got != 1 {
		t.Errorf("não lidas do Beto: %d", got)
	}

	// --- campos por tipo ---
	type exp struct {
		id   string
		typ  model.MsgType
		text string
		chk  func(m *model.Message) string
	}
	exps := []exp{
		{"A1", model.TypeText, "oi (editado)", func(m *model.Message) string {
			if !m.Edited || m.SenderName != "Ana Souza" || m.SenderJID != tAna.String() || m.Status != model.StatusPending {
				return fmt.Sprintf("edited=%v nome=%q sender=%q status=%d", m.Edited, m.SenderName, m.SenderJID, m.Status)
			}
			if len(m.Reactions) != 2 || m.Reactions[0] != (model.Reaction{SenderJID: tAna.String(), Emoji: "❤️"}) ||
				m.Reactions[1] != (model.Reaction{SenderJID: tMe.String(), Emoji: "😂"}) {
				return fmt.Sprintf("reações %+v", m.Reactions)
			}
			return ""
		}},
		{"A2", model.TypeImage, "foto", func(m *model.Message) string {
			if m.QuotedID != "A1" || m.QuotedSender != tAna.String() || m.QuotedPreview != "oi" || m.Width != 640 || m.Height != 480 ||
				!bytes.Equal(m.Thumb, tinyJPEG) || len(m.MediaMeta) == 0 || m.Mime != "image/jpeg" || m.FileSize != 12345 {
				return fmt.Sprintf("%+v", *m)
			}
			if len(m.Reactions) != 1 || m.Reactions[0].Emoji != "🔥" {
				return fmt.Sprintf("reação cifrada: %+v", m.Reactions)
			}
			return ""
		}},
		{"A3", model.TypeRevoked, "", func(m *model.Message) string {
			if m.Thumb != nil || m.MediaMeta != nil || m.Duration != 0 {
				return "revogada guardou mídia"
			}
			return ""
		}},
		{"A4", model.TypeGIF, "", nil},
		{"A5", model.TypeVoice, "", func(m *model.Message) string {
			if m.Duration != 7 || len(m.Waveform) != 64 {
				return fmt.Sprintf("dur=%d wf=%d", m.Duration, len(m.Waveform))
			}
			return ""
		}},
		{"A6", model.TypeAudio, "", func(m *model.Message) string {
			if m.Duration != 185 || len(m.Reactions) != 0 {
				return fmt.Sprintf("dur=%d reações=%v", m.Duration, m.Reactions)
			}
			return ""
		}},
		{"A7", model.TypeDocument, "segue", func(m *model.Message) string {
			if m.FileName != "relatorio.pdf" || m.Mime != "application/pdf" || m.FileSize != 40960 {
				return fmt.Sprintf("%q %q %d", m.FileName, m.Mime, m.FileSize)
			}
			return ""
		}},
		{"A8", model.TypeSticker, "", func(m *model.Message) string {
			var x map[string]any
			if json.Unmarshal([]byte(m.Extra), &x) != nil || x["animated"] != true {
				return "Extra: " + m.Extra
			}
			return ""
		}},
		{"A9", model.TypeLocation, "", func(m *model.Message) string {
			var x struct {
				Lat, Lng      float64
				Name, Address string
			}
			if json.Unmarshal([]byte(m.Extra), &x) != nil || x.Lat != -23.5 || x.Lng != -46.6 || x.Name != "Paulista" || x.Address != "Av. Paulista" {
				return "Extra: " + m.Extra
			}
			return ""
		}},
		{"A10", model.TypeLocation, "", nil},
		{"A11", model.TypeContact, "Zé", func(m *model.Message) string {
			var x struct {
				Contacts []struct{ Name, Vcard string }
			}
			if json.Unmarshal([]byte(m.Extra), &x) != nil || len(x.Contacts) != 1 || x.Contacts[0].Name != "Zé" || !strings.Contains(x.Contacts[0].Vcard, "VCARD") {
				return "Extra: " + m.Extra
			}
			return ""
		}},
		{"A12", model.TypeContact, "2 contatos", nil},
		{"A13", model.TypePoll, "Pizza?", func(m *model.Message) string {
			var pe pollExtra
			if json.Unmarshal([]byte(m.Extra), &pe) != nil || pe.Max != 1 || len(pe.Options) != 2 {
				return "Extra: " + m.Extra
			}
			if len(pe.Options[0].Voters) != 1 || pe.Options[0].Voters[0] != tAna.String() ||
				len(pe.Options[1].Voters) != 1 || pe.Options[1].Voters[0] != tMe.String() {
				return "votos: " + m.Extra
			}
			return ""
		}},
		{"A14", model.TypeSystem, "Chamada de vídeo perdida", nil},
		{"A15", model.TypeText, "Convite para o grupo “Família”\nentra aí", nil},
		{"A16", model.TypeEvent, "Churrasco", nil},
		{"A17", model.TypeUnsupported, "Mensagem não suportada neste aplicativo. Veja no celular.", nil},
		{"A18", model.TypeText, "some em 7 dias", nil},
		{"A19", model.TypeImage, "", func(m *model.Message) string {
			if !m.ViewOnce {
				return "view once não marcada"
			}
			return ""
		}},
		{"A20", model.TypeSystem, "Ana Souza ativou as mensagens temporárias (7 dias)", nil},
		{"A21", model.TypeText, "olha https://exemplo.com", func(m *model.Message) string {
			if !strings.Contains(m.Extra, `"link"`) || m.Thumb == nil {
				return "Extra: " + m.Extra
			}
			return ""
		}},
		{"A22", model.TypeText, "encaminhada", func(m *model.Message) string {
			if !m.Forwarded {
				return "não marcada como encaminhada"
			}
			return ""
		}},
	}
	for _, x := range exps {
		m := e.msg(tAna, x.id)
		if m == nil {
			t.Errorf("%s: não gravada", x.id)
			continue
		}
		if m.Type != x.typ || (x.text != "" && m.Text != x.text) {
			t.Errorf("%s: tipo %s texto %q (esperado %s %q)", x.id, m.Type, m.Text, x.typ, x.text)
		}
		if x.chk != nil {
			if s := x.chk(m); s != "" {
				t.Errorf("%s: %s", x.id, s)
			}
		}
	}
	if m := e.msg(tAna, "K1"); m != nil {
		t.Errorf("distribuição de chave virou mensagem: %+v", m)
	}

	// enviada pelo celular
	b1 := e.msg(tBeto, "B1")
	if b1 == nil || !b1.FromMe || b1.Status != model.StatusSent || b1.SenderJID != tMe.String() || b1.Text != "do celular" {
		t.Errorf("DeviceSent: %+v", b1)
	}
	if b2 := e.msg(tBeto, "B2"); b2 == nil || b2.Type != model.TypeRevoked {
		t.Errorf("B2 revogada: %+v", b2)
	}
	if ch := e.chat(tBeto); ch.LastPreview != "Mensagem apagada" {
		t.Errorf("prévia após revogar a última: %q", ch.LastPreview)
	}

	// grupo
	g := map[string]*model.Message{}
	for _, id := range []string{"G1", "G2", "G3", "G4", "G5"} {
		g[id] = e.msg(tGroup, id)
		if g[id] == nil {
			t.Fatalf("%s não gravada", id)
		}
	}
	if g["G1"].SenderName != "Beto" || len(g["G1"].Mentions) != 1 || g["G1"].Mentions[0] != tAna.String() {
		t.Errorf("G1: %+v", g["G1"])
	}
	for _, id := range []string{"G2", "G3"} {
		if g[id].SenderJID != itCarla.String() || g[id].SenderName != "Carlinha" {
			t.Errorf("%s: remetente LID não normalizado: %q %q", id, g[id].SenderJID, g[id].SenderName)
		}
	}
	if g["G2"].Type != model.TypeRevoked {
		t.Errorf("G2 deveria estar revogada: %+v", g["G2"])
	}
	if g["G4"].SenderName != "Dani" {
		t.Errorf("G4 (LID sem número): nome %q, esperado o push name", g["G4"].SenderName)
	}
	if !g["G5"].FromMe || g["G5"].SenderName != "" {
		t.Errorf("G5 (minha, enviada por LID): %+v", g["G5"])
	}
	if ch := e.chat(tGroup); ch.Unread != 4 {
		t.Errorf("não lidas do grupo: %d (G1..G4)", ch.Unread)
	}
	// conversa por LID caiu no número
	if ms := walkBack(t, e.st, itCarla.String(), 50); len(ms) != 2 {
		t.Errorf("mensagens da Carla no número: %d", len(ms))
	}
	if u := e.msg(itUnknown, "U1"); u == nil || u.SenderName != "Fulano" {
		t.Errorf("desconhecido: %+v", u)
	}

	// --- eventos: um EvMessageNew por mensagem nova, sempre seguido de EvChat da conversa ---
	evs := e.log.snapshot()
	news := map[string]int{}
	for i, ev := range evs {
		if n, ok := ev.(model.EvMessageNew); ok {
			news[n.ChatJID+"|"+n.ID]++
			if i+1 >= len(evs) || evs[i+1] != (model.EvChat{JID: n.ChatJID}) {
				t.Errorf("EvMessageNew %s sem EvChat em seguida", n.ID)
			}
			if !n.Notify && n.ChatJID == tAna.String() && n.ID == "A1" {
				t.Errorf("A1 recente deveria notificar")
			}
			if n.Notify && (n.ID == "B1" || n.ID == "G5" || n.ID == "A20" || n.ID == "A14") {
				t.Errorf("%s não deveria notificar", n.ID)
			}
		}
	}
	for k, n := range news {
		if n != 1 {
			t.Errorf("EvMessageNew %s emitido %d vezes", k, n)
		}
	}
	total := 0
	for jid := range want {
		total += len(walkBack(t, e.st, jid, 50))
	}
	if len(news) != total {
		t.Errorf("EvMessageNew: %d, mensagens gravadas: %d", len(news), total)
	}
	if countEv[model.EvMessageChanged](e.log, func(v model.EvMessageChanged) bool { return v.ID == "A1" }) < 4 {
		t.Errorf("reações/edição de A1 deveriam emitir EvMessageChanged")
	}

	// --- idempotência: tudo de novo não muda nada ---
	before := e.allChats()
	counts := map[string]int{}
	for jid := range want {
		counts[jid] = len(walkBack(t, e.st, jid, 50))
	}
	a1 := e.msg(tAna, "A1")
	e.log.reset()
	e.inject(liveScript(base)...)
	e.inject(e.actionScript(base)...)
	after := e.allChats()
	for jid, ch := range before {
		if after[jid] != ch {
			t.Errorf("reinjeção mudou a conversa %s:\n antes %+v\n depois %+v", jid, ch, after[jid])
		}
		if n := len(walkBack(t, e.st, jid, 50)); n != counts[jid] {
			t.Errorf("reinjeção duplicou mensagens em %s: %d → %d", jid, counts[jid], n)
		}
	}
	if a := e.msg(tAna, "A1"); len(a.Reactions) != len(a1.Reactions) || a.Text != a1.Text {
		t.Errorf("reinjeção mudou A1: %+v", a)
	}
	if n := countEv[model.EvMessageNew](e.log, nil); n != 0 {
		t.Errorf("reinjeção emitiu %d EvMessageNew", n)
	}
}

func TestITPlaceholderAndUndecryptable(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Minute)
	info := types.MessageInfo{MessageSource: types.MessageSource{Chat: tAna, Sender: tAna}, ID: "PH1", Timestamp: base, PushName: "Aninha"}
	e.inject(&events.UndecryptableMessage{Info: info})
	m := e.msg(tAna, "PH1")
	if m == nil || m.Extra != pendingExtra || m.Type != model.TypeUnsupported {
		t.Fatalf("marcador: %+v", m)
	}
	if ch := e.chat(tAna); ch.Unread != 1 || ch.LastPreview == "" {
		t.Fatalf("conversa com marcador: %+v", ch)
	}
	if n := countEv[model.EvMessageNew](e.log, func(v model.EvMessageNew) bool { return v.Notify }); n != 0 {
		t.Errorf("marcador não deveria notificar")
	}
	e.inject(live(tAna, tAna, "PH1", base, txt("chegou")))
	m = e.msg(tAna, "PH1")
	if m.Text != "chegou" || m.Extra != "" || m.Type != model.TypeText {
		t.Fatalf("marcador não substituído: %+v", m)
	}
	ch := e.chat(tAna)
	if ch.Unread != 1 || ch.LastPreview != "chegou" {
		t.Errorf("após substituir: %+v", ch)
	}
	// visualização única indisponível
	info2 := info
	info2.ID = "VO1"
	e.inject(&events.UndecryptableMessage{Info: info2, IsUnavailable: true, UnavailableType: events.UnavailableTypeViewOnce})
	if m := e.msg(tAna, "VO1"); m == nil || !m.ViewOnce || m.Extra != "" {
		t.Errorf("view once indisponível: %+v", m)
	}
	// falha "esconder" não vira mensagem
	info3 := info
	info3.ID = "HID"
	e.inject(&events.UndecryptableMessage{Info: info3, DecryptFailMode: events.DecryptFailHide})
	if e.msg(tAna, "HID") != nil {
		t.Error("DecryptFailHide virou mensagem")
	}
}

func TestITReceipts(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Hour)
	// minhas mensagens (do celular) para Ana, grupo e Carla (LID)
	e.inject(
		live(tAna, tMe, "M1", base, &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{DestinationJID: proto.String(tAna.String()), Message: txt("1")}}),
		live(tAna, tMe, "M2", base.Add(time.Second), txt("2")),
		live(tAna, tMe, "M3", base.Add(2*time.Second), &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(3)}}),
		live(tGroup, tMe, "GM1", base.Add(3*time.Second), txt("grupo")),
		live(itCarlaL, itMeLID, "CM1", base.Add(4*time.Second), txt("carla"), withRecipientAlt(itCarla)),
	)
	if e.chat(itCarla) == nil || e.chat(itCarlaL) != nil {
		t.Fatalf("mensagem minha para LID com RecipientAlt deveria ir para o número")
	}
	rc := func(chat, sender types.JID, typ types.ReceiptType, fromMe bool, ids ...string) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: fromMe,
			IsGroup: chat.Server == types.GroupServer}, MessageIDs: ids, Type: typ, Timestamp: time.Now()}
	}
	st := func(chat types.JID, id string) model.Status { return e.msg(chat, id).Status }
	e.log.reset()
	e.inject(rc(tAna, tAna, types.ReceiptTypeDelivered, false, "M1", "M2"))
	if st(tAna, "M1") != model.StatusDelivered || st(tAna, "M2") != model.StatusDelivered || st(tAna, "M3") != model.StatusSent {
		t.Fatalf("entregue: %d %d %d", st(tAna, "M1"), st(tAna, "M2"), st(tAna, "M3"))
	}
	if n := countEv[model.EvMessageChanged](e.log, nil); n != 2 {
		t.Errorf("EvMessageChanged após entregue: %d", n)
	}
	e.inject(rc(tAna, tAna, types.ReceiptTypeRead, false, "M1", "M2", "M3"))
	e.inject(rc(tAna, tAna, types.ReceiptTypeDelivered, false, "M1")) // atrasado: não rebaixa
	if st(tAna, "M1") != model.StatusRead || st(tAna, "M3") != model.StatusRead {
		t.Fatalf("lida: %d %d", st(tAna, "M1"), st(tAna, "M3"))
	}
	e.inject(rc(tAna, tAna, types.ReceiptTypePlayed, false, "M3"))
	if st(tAna, "M3") != model.StatusPlayed {
		t.Fatalf("ouvida: %d", st(tAna, "M3"))
	}
	if ch := e.chat(tAna); ch.LastStatus != model.StatusPlayed || !ch.LastFromMe {
		t.Errorf("status na lista: %+v", ch)
	}
	// tipos que não mudam nada
	e.log.reset()
	for _, typ := range []types.ReceiptType{types.ReceiptTypeSender, types.ReceiptTypeRetry, types.ReceiptTypeServerError,
		types.ReceiptTypeInactive, types.ReceiptTypePeerMsg, types.ReceiptTypeHistorySync, types.ReceiptTypePlayedSelf} {
		e.inject(rc(tAna, tAna, typ, false, "M1", "M2"))
	}
	e.inject(rc(tAna, tAna, types.ReceiptTypeRead, false, "NAOEXISTE"))
	if n := len(e.log.snapshot()); n != 0 {
		t.Errorf("recibos irrelevantes emitiram %d eventos: %v", n, e.log.snapshot())
	}
	// grupo: recibo por LID e por número
	e.inject(rc(tGroup, itCarlaL, types.ReceiptTypeDelivered, false, "GM1"), rc(tGroup, tBeto, types.ReceiptTypeRead, false, "GM1"))
	if st(tGroup, "GM1") != model.StatusRead {
		t.Errorf("grupo: %d", st(tGroup, "GM1"))
	}
	// recibo vindo do LID da Carla
	e.inject(rc(itCarlaL, itCarlaL, types.ReceiptTypeRead, false, "CM1"))
	if st(itCarla, "CM1") != model.StatusRead {
		t.Errorf("recibo por LID: %d", st(itCarla, "CM1"))
	}

	// não lidas zeradas por leitura em outro aparelho
	e.inject(
		live(tAna, tAna, "IN1", base.Add(10*time.Second), txt("a")),
		live(tAna, tAna, "IN2", base.Add(11*time.Second), txt("b")),
		live(tAna, tAna, "IN3", base.Add(12*time.Second), txt("c")),
	)
	if ch := e.chat(tAna); ch.Unread != 3 {
		t.Fatalf("não lidas: %d", ch.Unread)
	}
	e.inject(rc(tAna, tMe, types.ReceiptTypeRead, true, "IN1", "IN2")) // li 2 de 3 no celular
	if ch := e.chat(tAna); ch.Unread != 1 {
		t.Errorf("após ler 2 no celular: %d", ch.Unread)
	}
	e.inject(rc(tAna, tMe, types.ReceiptTypeReadSelf, true, "IN3"))
	if ch := e.chat(tAna); ch.Unread != 0 {
		t.Errorf("após read-self: %d", ch.Unread)
	}
}

func TestITAppStateAndContacts(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Hour)
	e.inject(
		live(tAna, tAna, "A1", base, txt("1")),
		live(tAna, tAna, "A2", base.Add(time.Second), txt("2")),
		live(tAna, tMe, "A3", base.Add(2*time.Second), txt("3")),
		live(tBeto, tBeto, "B1", base.Add(3*time.Second), txt("beto")),
		live(itCarlaL, itCarlaL, "C1", base.Add(4*time.Second), txt("carla"), withSenderAlt(itCarla)),
		live(itUnknown, itUnknown, "U1", base.Add(5*time.Second), txt("?")),
	)
	t0 := time.Now()
	// fixar/silenciar/arquivar (inclusive por LID)
	e.inject(
		&events.Pin{JID: tAna, Timestamp: t0, Action: &waSyncAction.PinAction{Pinned: proto.Bool(true)}},
		&events.Pin{JID: itCarlaL, Timestamp: t0, Action: &waSyncAction.PinAction{Pinned: proto.Bool(true)}},
		&events.Mute{JID: tBeto, Timestamp: t0, Action: &waSyncAction.MuteAction{Muted: proto.Bool(true), MuteEndTimestamp: proto.Int64(time.Now().Add(8 * time.Hour).UnixMilli())}},
		&events.Mute{JID: itUnknown, Timestamp: t0, Action: &waSyncAction.MuteAction{Muted: proto.Bool(true), MuteEndTimestamp: proto.Int64(-1)}},
		&events.Archive{JID: itUnknown, Timestamp: t0, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}},
		&events.Pin{JID: types.NewJID("5599999999999", types.DefaultUserServer), Timestamp: t0, Action: &waSyncAction.PinAction{Pinned: proto.Bool(true)}},
	)
	if ch := e.chat(tAna); !ch.Pinned {
		t.Error("Ana não fixada")
	}
	if ch := e.chat(itCarla); ch == nil || !ch.Pinned {
		t.Errorf("Carla (pin por LID) não fixada: %+v", ch)
	}
	if ch := e.chat(tBeto); ch.MutedUntil < time.Now().Unix() {
		t.Errorf("Beto silenciado: %d", ch.MutedUntil)
	}
	if ch := e.chat(itUnknown); ch.MutedUntil != -1 || !ch.Archived {
		t.Errorf("desconhecido silenciado para sempre e arquivado: %+v", ch)
	}
	if len(e.allChats()) != 4 {
		t.Errorf("pin de conversa inexistente criou conversa: %v", e.allChats())
	}
	list, _ := e.st.Chats(false)
	if len(list) != 3 || !list[0].Pinned || !list[1].Pinned || list[2].JID != tBeto.String() {
		t.Errorf("ordem da lista: %+v", list)
	}
	// mensagem nova em conversa silenciada não notifica; arquivada também não
	e.log.reset()
	now := time.Now()
	e.inject(live(tBeto, tBeto, "B2", now, txt("silêncio")), live(itUnknown, itUnknown, "U2", now, txt("arquivada")), live(tAna, tAna, "A4", now, txt("toca")))
	for _, v := range e.log.snapshot() {
		if n, ok := v.(model.EvMessageNew); ok && n.Notify != (n.ID == "A4") {
			t.Errorf("Notify de %s = %v", n.ID, n.Notify)
		}
	}
	// estrela
	e.inject(&events.Star{ChatJID: tAna, MessageID: "A1", Action: &waSyncAction.StarAction{Starred: proto.Bool(true)}})
	if !e.msg(tAna, "A1").Starred {
		t.Error("estrela")
	}
	if st, _ := e.st.Starred("", 10); len(st) != 1 {
		t.Errorf("Starred: %d", len(st))
	}
	// marcar como não lida / lida
	e.inject(&events.MarkChatAsRead{JID: tBeto, Action: &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(true)}})
	if ch := e.chat(tBeto); ch.Unread != 0 {
		t.Errorf("marcada como lida: %d", ch.Unread)
	}
	e.inject(&events.MarkChatAsRead{JID: tBeto, Action: &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(false)}})
	if ch := e.chat(tBeto); ch.Unread != -1 {
		t.Errorf("marcada como não lida: %d", ch.Unread)
	}
	e.inject(live(tBeto, tBeto, "B3", time.Now(), txt("nova")))
	if ch := e.chat(tBeto); ch.Unread != 1 {
		t.Errorf("-1 + nova mensagem: %d", ch.Unread)
	}
	// apagar para mim a última: prévia recalculada
	e.log.reset()
	e.inject(&events.DeleteForMe{ChatJID: tAna, MessageID: "A4", IsFromMe: false})
	if e.msg(tAna, "A4") != nil {
		t.Error("A4 não apagada")
	}
	checkChatSummary(t, e.st, *e.chat(tAna))
	if ch := e.chat(tAna); ch.LastPreview != "3" || !ch.LastFromMe {
		t.Errorf("prévia após apagar a última: %+v", ch)
	}
	if countEv[model.EvMessageChanged](e.log, func(v model.EvMessageChanged) bool { return v.Deleted && v.ID == "A4" }) != 1 {
		t.Error("EvMessageChanged{Deleted} esperado")
	}
	// limpar conversa: fica na lista, sem mensagens nem prévia
	e.inject(&events.ClearChat{JID: tBeto})
	if ch := e.chat(tBeto); ch == nil || ch.LastPreview != "" || ch.Unread != 0 || ch.LastTS == 0 {
		t.Errorf("limpar: %+v", ch)
	}
	if ms, _ := e.st.MessagesBefore(tBeto.String(), nil, 10); len(ms) != 0 {
		t.Errorf("limpar deixou %d mensagens", len(ms))
	}
	// apagar conversa
	e.log.reset()
	e.inject(&events.DeleteChat{JID: itCarlaL})
	if e.chat(itCarla) != nil {
		t.Error("DeleteChat por LID não apagou a conversa do número")
	}
	if countEv[model.EvChat](e.log, func(v model.EvChat) bool { return v.Deleted && v.JID == itCarla.String() }) != 1 {
		t.Error("EvChat{Deleted} esperado")
	}

	// contato salvo muda o nome; push name só vale sem contato salvo
	must(t, e.c.PutContactForTest(tBeto.String(), "Roberto Lima", ""))
	e.inject(&events.Contact{JID: tBeto, Timestamp: time.Now(), Action: &waSyncAction.ContactAction{FullName: proto.String("Roberto Lima")}})
	if n := e.chat(tBeto).Name; n != "Roberto Lima" {
		t.Errorf("contato: %q", n)
	}
	must(t, e.c.PutContactForTest(itUnknown.String(), "", "Fulano"))
	e.inject(&events.PushName{JID: itUnknown, NewPushName: "Fulano"})
	if n := e.chat(itUnknown).Name; n != "Fulano" {
		t.Errorf("push name: %q", n)
	}
	must(t, e.c.PutContactForTest(tAna.String(), "", "Outro"))
	e.inject(&events.PushName{JID: tAna, NewPushName: "Outro"})
	if n := e.chat(tAna).Name; n != "Ana Souza" {
		t.Errorf("push name não pode passar por cima do contato salvo: %q", n)
	}
	if got := e.c.DisplayName(tMe.String()); got != "Você" {
		t.Errorf("DisplayName(eu) = %q", got)
	}

	// grupos: entrar, mudar nome, entra/sai
	e.log.reset()
	e.inject(&events.JoinedGroup{Type: "new", Sender: &tBeto, GroupInfo: types.GroupInfo{JID: itGroup2, GroupName: types.GroupName{Name: "Trabalho"}}})
	ch := e.chat(itGroup2)
	if ch == nil || ch.Name != "Trabalho" || !ch.IsGroup || ch.LastTS == 0 || ch.LastPreview != "Roberto Lima adicionou você" || ch.Unread != 0 {
		t.Errorf("JoinedGroup: %+v", ch)
	}
	e.inject(&events.JoinedGroup{Type: "new", Sender: &tBeto, GroupInfo: types.GroupInfo{JID: itGroup2, GroupName: types.GroupName{Name: "Trabalho"}}})
	if ms, _ := e.st.MessagesBefore(itGroup2.String(), nil, 10); len(ms) != 1 {
		t.Errorf("JoinedGroup repetido duplicou o aviso: %d", len(ms))
	}
	sender := itCarlaL
	e.inject(&events.GroupInfo{JID: itGroup2, Sender: &sender, SenderPN: &itCarla, Timestamp: time.Now(),
		Name: &types.GroupName{Name: "Trabalho 2"}, Join: []types.JID{tAna}, Leave: []types.JID{itCarla}})
	if n := e.chat(itGroup2).Name; n != "Trabalho 2" {
		t.Errorf("assunto: %q", n)
	}
	ms := walkBack(t, e.st, itGroup2.String(), 10)
	var texts []string
	for _, m := range ms {
		texts = append(texts, m.Text)
	}
	joined := strings.Join(texts, "|")
	for _, w := range []string{"Carlinha mudou o nome do grupo para “Trabalho 2”", "Carlinha adicionou Ana Souza", "Carlinha saiu"} {
		if !strings.Contains(joined, w) {
			t.Errorf("faltou %q em %q", w, joined)
		}
	}
	if e.c.DisplayName(itGroup2.String()) != "Trabalho 2" {
		t.Errorf("DisplayName do grupo: %q", e.c.DisplayName(itGroup2.String()))
	}
	if ch := e.chat(itGroup2); ch.Unread != 0 {
		t.Errorf("mensagens de sistema contaram como não lidas: %d", ch.Unread)
	}
}

func TestITPresenceConnAndOffline(t *testing.T) {
	e := newIT(t)
	e.inject(
		&events.ChatPresence{MessageSource: types.MessageSource{Chat: itCarlaL, Sender: itCarlaL}, State: types.ChatPresenceComposing},
		&events.ChatPresence{MessageSource: types.MessageSource{Chat: tGroup, Sender: tBeto, IsGroup: true}, State: types.ChatPresenceComposing, Media: types.ChatPresenceMediaAudio},
		&events.ChatPresence{MessageSource: types.MessageSource{Chat: tAna, Sender: tAna}, State: types.ChatPresencePaused},
		&events.Presence{From: itCarlaL},
		&events.Presence{From: tAna, Unavailable: true, LastSeen: time.Unix(1765000000, 0)},
	)
	var typ []model.EvTyping
	var pres []model.EvPresence
	for _, v := range e.log.snapshot() {
		switch x := v.(type) {
		case model.EvTyping:
			typ = append(typ, x)
		case model.EvPresence:
			pres = append(pres, x)
		}
	}
	wantT := []model.EvTyping{
		{ChatJID: itCarla.String(), SenderJID: itCarla.String(), Typing: true},
		{ChatJID: tGroup.String(), SenderJID: tBeto.String(), Typing: true, Audio: true},
		{ChatJID: tAna.String(), SenderJID: tAna.String()},
	}
	if fmt.Sprint(typ) != fmt.Sprint(wantT) {
		t.Errorf("digitando:\n %+v\n %+v", typ, wantT)
	}
	wantP := []model.EvPresence{{JID: itCarla.String(), Online: true}, {JID: tAna.String(), LastSeen: 1765000000}}
	if fmt.Sprint(pres) != fmt.Sprint(wantP) {
		t.Errorf("presença:\n %+v\n %+v", pres, wantP)
	}
	if e.allChats()[itCarla.String()].JID != "" {
		t.Error("presença não deveria criar conversa")
	}

	// conexão e rajada offline
	e.log.reset()
	e.inject(&events.Connected{}, &events.OfflineSyncPreview{Total: 3, Messages: 2})
	now := time.Now()
	e.inject(live(tAna, tAna, "OFF1", now, txt("perdida 1")), live(tAna, tAna, "OFF2", now, txt("perdida 2")))
	e.inject(&events.OfflineSyncCompleted{Count: 3})
	e.inject(live(tAna, tAna, "ON1", now, txt("ao vivo")))
	var conns []model.ConnState
	for _, v := range e.log.snapshot() {
		switch x := v.(type) {
		case model.EvConn:
			conns = append(conns, x.State)
		case model.EvMessageNew:
			if x.Notify != (x.ID == "ON1") {
				t.Errorf("Notify de %s = %v", x.ID, x.Notify)
			}
		}
	}
	if fmt.Sprint(conns) != fmt.Sprint([]model.ConnState{model.ConnConnected, model.ConnConnected}) {
		t.Errorf("estados: %v", conns)
	}
	if ch := e.chat(tAna); ch.Unread != 3 {
		t.Errorf("não lidas após rajada offline: %d", ch.Unread)
	}

	// desconexão, banimento temporário, sessão removida
	e.log.reset()
	e.inject(&events.Disconnected{}, &events.KeepAliveTimeout{}, &events.KeepAliveRestored{}, &events.StreamReplaced{},
		&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	conns = nil
	for _, v := range e.log.snapshot() {
		if x, ok := v.(model.EvConn); ok {
			conns = append(conns, x.State)
		}
	}
	wantC := []model.ConnState{model.ConnDisconnected, model.ConnDisconnected, model.ConnConnected, model.ConnDisconnected, model.ConnLoggedOut}
	if fmt.Sprint(conns) != fmt.Sprint(wantC) {
		t.Errorf("estados: %v, esperado %v", conns, wantC)
	}
	select {
	case <-e.c.relogin:
	default:
		t.Error("LoggedOut deveria pedir novo pareamento")
	}
	if e.chat(tAna) == nil {
		t.Error("LoggedOut não deve apagar conversas (só a troca de conta)")
	}

	// pareamento novo com OUTRA conta apaga as conversas antigas
	other := types.NewJID("5511977776666", types.DefaultUserServer)
	other.Device = 1
	e.log.reset()
	e.inject(&events.PairSuccess{ID: other})
	if len(e.allChats()) != 0 {
		t.Errorf("troca de conta manteve conversas: %v", e.allChats())
	}
	if countEv[model.EvChatsReset](e.log, nil) != 1 {
		t.Error("EvChatsReset esperado na troca de conta")
	}
}

// TestITConcurrency injeta mensagens, recibos, ações e um bloco de histórico em paralelo
// (a whatsmeow despacha histórico numa goroutine separada das mensagens ao vivo).
func TestITConcurrency(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Hour)
	const workers, perWorker = 8, 60
	chats := []types.JID{tAna, tBeto, itCarlaL, tGroup}
	var wg sync.WaitGroup
	hs := bigHistory(histSpec{convs: 40, msgsPer: 50, base: base.Add(-48 * time.Hour), seed: 2})
	wg.Add(1)
	go func() {
		defer wg.Done()
		e.inject(&events.HistorySync{Data: hs.data})
	}()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				chat := chats[(w+i)%len(chats)]
				sender := chat
				var opts []msgOpt
				if chat.Server == types.GroupServer {
					sender = tBeto
				}
				if chat == itCarlaL {
					opts = append(opts, withSenderAlt(itCarla))
				}
				id := fmt.Sprintf("W%d-%d", w, i)
				ts := base.Add(time.Duration(i) * time.Second)
				e.inject(live(chat, sender, id, ts, txt(id), opts...))
				if i%5 == 0 {
					// minha mensagem + recibo + reação em seguida
					mid := "ME" + id
					e.inject(live(chat, tMe, mid, ts, txt(mid)))
					e.inject(&events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: chat.Server == types.GroupServer},
						MessageIDs: []string{mid}, Type: types.ReceiptTypeRead})
					e.inject(live(chat, sender, "RX"+id, ts, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
						Key: mkey(chat, mid, true, types.EmptyJID), Text: proto.String("👍")}}, opts...))
				}
				if i%7 == 0 {
					e.inject(&events.ChatPresence{MessageSource: types.MessageSource{Chat: chat, Sender: sender}, State: types.ChatPresenceComposing})
				}
			}
		}(w)
	}
	wg.Wait()

	all := e.allChats()
	for _, j := range []types.JID{tAna, tBeto, itCarla, tGroup} {
		ch, ok := all[j.String()]
		if !ok {
			t.Fatalf("faltou %s", j)
		}
		ms := walkBack(t, e.st, j.String(), 37)
		recv, mine := 0, 0
		for _, m := range ms {
			if m.FromMe {
				mine++
				if m.Status != model.StatusRead {
					t.Errorf("%s: recibo perdido em %s (%d)", j, m.ID, m.Status)
				}
				if len(m.Reactions) != 1 {
					t.Errorf("%s: reação perdida em %s", j, m.ID)
				}
			} else {
				recv++
			}
		}
		if recv != workers*perWorker/len(chats) || mine != recv/5 {
			t.Errorf("%s: %d recebidas, %d minhas", j, recv, mine)
		}
		if ch.Unread != recv {
			t.Errorf("%s: não lidas %d, esperado %d", j, ch.Unread, recv)
		}
		checkChatSummary(t, e.st, ch)
	}
	if all[itCarlaL.String()].JID != "" {
		t.Error("conversa duplicada pelo LID")
	}
	waitNames(e, hs) // os push names do bloco renomeiam as conversas em segundo plano
	hs.check(t, e, false)
}

var _ = store.Preview

// TestITFullSyncReconcileAndCalls: sincronização completa de app state (sem eventos individuais,
// lida do store da whatsmeow), contatos em massa, chamadas perdidas e troca de foto.
func TestITFullSyncReconcileAndCalls(t *testing.T) {
	e := newIT(t)
	base := time.Now().Add(-time.Hour)
	e.inject(
		live(tAna, tAna, "A1", base, txt("1")),
		live(tBeto, tBeto, "B1", base, txt("2")),
		live(itCarlaL, itCarlaL, "C1", base, txt("3"), withSenderAlt(itCarla)),
	)
	ctx := context.Background()
	cs := e.c.wa().Store.ChatSettings
	must(t, cs.PutPinned(ctx, tAna, true))
	must(t, cs.PutArchived(ctx, tBeto, true))
	must(t, cs.PutMutedUntil(ctx, itCarlaL, time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC))) // gravado só sob o LID
	e.log.reset()
	e.inject(&events.AppStateSyncComplete{Name: "regular_low"})
	waitFor(t, func() bool {
		a, b, c := e.chat(tAna), e.chat(tBeto), e.chat(itCarla)
		return a.Pinned && b.Archived && c.MutedUntil == -1
	}, "reconcileChatSettings")
	waitFor(t, func() bool { return countEv[model.EvChatsReset](e.log, nil) > 0 }, "EvChatsReset da reconciliação")

	// contatos em massa (critical_unblock_low): nomes recalculados
	must(t, e.c.PutContactForTest(tBeto.String(), "Roberto", ""))
	must(t, e.c.PutContactForTest(itCarla.String(), "Carla Dias", ""))
	e.inject(&events.AppStateSyncComplete{Name: "critical_unblock_low"})
	waitFor(t, func() bool { return e.chat(tBeto).Name == "Roberto" && e.chat(itCarla).Name == "Carla Dias" }, "refreshAllChatNames")

	// chamada perdida de um LID (com número alternativo) e de grupo; chamada atendida não registra
	now := time.Now()
	e.inject(
		&events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: itCarlaL, CallCreatorAlt: itCarla, CallID: "c1", Timestamp: now}},
		&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: itCarlaL, CallID: "c1"}, Reason: "timeout"},
		&events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: tAna, CallID: "c2", Timestamp: now}},
		&events.CallAccept{BasicCallMeta: types.BasicCallMeta{From: tAna, CallID: "c2"}},
		&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: tAna, CallID: "c2"}},
		&events.CallOfferNotice{BasicCallMeta: types.BasicCallMeta{From: tBeto, CallID: "c3", Timestamp: now, GroupJID: tGroup}, Media: "video", Type: "group"},
		&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: tBeto, CallID: "c3", GroupJID: tGroup}},
		// LID sem mapeamento conhecido, mas com o número no CallCreatorAlt
		&events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: itDaniL, CallCreator: itDaniL, CallCreatorAlt: itUnknown, CallID: "c4", Timestamp: now}},
		&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: itDaniL, CallID: "c4"}},
	)
	if e.chat(itDaniL) != nil || e.msg(itUnknown, "call-c4") == nil {
		t.Errorf("chamada de LID sem mapeamento deveria usar o número alternativo: %v", e.allChats())
	}
	if m := e.msg(itCarla, "call-c1"); m == nil || m.Type != model.TypeSystem || m.Text != "Chamada de voz perdida" {
		t.Errorf("chamada perdida da Carla: %+v", m)
	}
	if e.chat(itCarlaL) != nil {
		t.Error("chamada de LID criou conversa duplicada")
	}
	if e.msg(tAna, "call-c2") != nil {
		t.Error("chamada atendida virou 'perdida'")
	}
	if m := e.msg(tGroup, "call-c3"); m == nil || m.Text != "Chamada de vídeo perdida" {
		t.Errorf("chamada de grupo: %+v", m)
	}
	// foto trocada: avatar em cache é descartado
	p := e.tools.AvatarPath(tAna.String())
	must(t, os.WriteFile(p, []byte("jpg"), 0o600))
	must(t, e.st.SetChatAvatar(tAna.String(), p))
	e.inject(&events.Picture{JID: tAna, Timestamp: now})
	if ch := e.chat(tAna); ch.AvatarPath != "" {
		t.Errorf("avatar não limpo: %q", ch.AvatarPath)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("arquivo do avatar antigo ficou")
	}
}

func waitFor(t *testing.T, f func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("tempo esgotado esperando %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
