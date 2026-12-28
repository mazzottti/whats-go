package wa

import (
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

type fakeResolver struct {
	lids  map[string]string // usuário LID -> número
	names map[string]string // JID -> nome
	me    types.JID
}

func (r fakeResolver) norm(j types.JID) types.JID {
	return normalizeJID(j, func(l types.JID) (types.JID, bool) {
		if pn, ok := r.lids[l.User]; ok {
			return types.NewJID(pn, types.DefaultUserServer), true
		}
		return types.EmptyJID, false
	})
}

func (r fakeResolver) nameOf(j types.JID) string {
	if n, ok := r.names[j.String()]; ok {
		return n
	}
	return formatPhone(j.User)
}

func (r fakeResolver) isSelf(j types.JID) bool { return j.User == r.me.User }
func (r fakeResolver) self() types.JID         { return r.me }

var (
	tMe    = types.NewJID("5511900000000", types.DefaultUserServer)
	tAna   = types.NewJID("5511988887777", types.DefaultUserServer)
	tBeto  = types.NewJID("5521977776666", types.DefaultUserServer)
	tGroup = types.NewJID("120363000000000001", types.GroupServer)
	tLID   = types.NewJID("123456789012345", types.HiddenUserServer)
	tRes   = fakeResolver{
		lids:  map[string]string{"123456789012345": "5521977776666"},
		names: map[string]string{tAna.String(): "Ana", tBeto.String(): "Beto"},
		me:    tMe,
	}
	tTS = time.Unix(1765400000, 0)
)

// dm monta um evento de mensagem individual recebida de Ana.
func dm(msg *waE2E.Message) *events.Message {
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: tAna, Sender: tAna},
			ID:            "MSG1", Timestamp: tTS, PushName: "Aninha",
		},
		RawMessage: msg,
	}
	return evt.UnwrapRaw()
}

func grp(sender types.JID, msg *waE2E.Message) *events.Message {
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: tGroup, Sender: sender, IsGroup: true},
			ID:            "GMSG1", Timestamp: tTS,
		},
		RawMessage: msg,
	}
	return evt.UnwrapRaw()
}

func mustNew(t *testing.T, evt *events.Message) *model.Message {
	t.Helper()
	p := convertEvent(evt, tRes)
	if p.kind != actNew {
		t.Fatalf("esperava mensagem nova, veio kind=%d", p.kind)
	}
	return p.msg
}

func TestConvertText(t *testing.T) {
	m := mustNew(t, dm(&waE2E.Message{Conversation: proto.String("oi")}))
	if m.Type != model.TypeText || m.Text != "oi" || m.ChatJID != tAna.String() || m.SenderJID != tAna.String() {
		t.Fatalf("texto: %+v", m)
	}
	if m.SenderName != "Ana" || m.TS != tTS.Unix() || m.ID != "MSG1" || m.FromMe {
		t.Fatalf("metadados: %+v", m)
	}
}

func TestConvertExtendedTextQuoteMentionsForwardLink(t *testing.T) {
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:          proto.String("olha https://exemplo.com @5521977776666"),
		MatchedText:   proto.String("https://exemplo.com"),
		Title:         proto.String("Exemplo"),
		Description:   proto.String("desc"),
		JPEGThumbnail: []byte{0xff, 0xd8, 1},
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String("Q1"),
			Participant:   proto.String(tLID.String()),
			QuotedMessage: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("praia")}},
			MentionedJID:  []string{tLID.String()},
			IsForwarded:   proto.Bool(true),
		},
	}}
	m := mustNew(t, dm(msg))
	if m.QuotedID != "Q1" || m.QuotedSender != tBeto.String() || m.QuotedPreview != "Foto: praia" {
		t.Fatalf("citação: %q %q %q", m.QuotedID, m.QuotedSender, m.QuotedPreview)
	}
	if !reflect.DeepEqual(m.Mentions, []string{tBeto.String()}) || !m.Forwarded {
		t.Fatalf("menções/encaminhada: %v %v", m.Mentions, m.Forwarded)
	}
	var ex map[string]map[string]string
	if err := json.Unmarshal([]byte(m.Extra), &ex); err != nil || ex["link"]["url"] != "https://exemplo.com" || ex["link"]["title"] != "Exemplo" {
		t.Fatalf("link: %s", m.Extra)
	}
	if len(m.Thumb) != 3 {
		t.Fatalf("thumb do link")
	}
}

// Marcação por identificador oculto (LID): o texto troca o identificador pelo número da
// pessoa, como a lista de marcados; sem mapeamento conhecido, nada muda.
func TestConvertMentionLID(t *testing.T) {
	other := types.NewJID("58712219762812", types.HiddenUserServer)
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String("@" + tLID.User + " esse do fim de semana, @" + other.User),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{tLID.String(), other.String()}},
	}}
	m := mustNew(t, grp(tAna, msg))
	if want := "@" + tBeto.User + " esse do fim de semana, @" + other.User; m.Text != want {
		t.Fatalf("texto: %q, esperado %q", m.Text, want)
	}
	if !reflect.DeepEqual(m.Mentions, []string{tBeto.String(), other.String()}) {
		t.Fatalf("menções: %v", m.Mentions)
	}
}

func TestConvertImageViewOnce(t *testing.T) {
	img := &waE2E.ImageMessage{
		Caption: proto.String("legenda"), Mimetype: proto.String("image/jpeg"),
		Width: proto.Uint32(800), Height: proto.Uint32(600), FileLength: proto.Uint64(12345),
		DirectPath: proto.String("/v/t62/abc"), MediaKey: []byte{1, 2, 3}, FileSHA256: []byte{4}, FileEncSHA256: []byte{5},
		JPEGThumbnail: []byte{0xff, 0xd8}, MediaKeyTimestamp: proto.Int64(99),
	}
	evt := dm(&waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: img}}})
	m := mustNew(t, evt)
	if m.Type != model.TypeImage || m.Text != "legenda" || m.Width != 800 || m.Height != 600 || m.FileSize != 12345 || m.Mime != "image/jpeg" {
		t.Fatalf("imagem: %+v", m)
	}
	if !m.ViewOnce || m.Thumb != nil { // visualização única não guarda miniatura
		t.Fatalf("view once/thumb: %v %v", m.ViewOnce, m.Thumb)
	}
	meta, err := decodeMeta(m.MediaMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "image" || meta.DirectPath != "/v/t62/abc" || meta.FileLength != 12345 || meta.KeyTimestamp != 99 ||
		!reflect.DeepEqual(meta.MediaKey, []byte{1, 2, 3}) || meta.GetMediaType() != whatsmeow.MediaImage {
		t.Fatalf("meta: %+v", meta)
	}
}

func TestConvertEphemeralVideoGIF(t *testing.T) {
	vid := &waE2E.VideoMessage{Seconds: proto.Uint32(12), Mimetype: proto.String("video/mp4"), DirectPath: proto.String("/v"),
		StreamingSidecar: []byte{9}}
	m := mustNew(t, dm(&waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{VideoMessage: vid}}}))
	if m.Type != model.TypeVideo || m.Duration != 12 {
		t.Fatalf("vídeo: %+v", m)
	}
	meta, _ := decodeMeta(m.MediaMeta)
	if meta.GetMediaType() != whatsmeow.MediaVideo || len(meta.Sidecar) != 1 {
		t.Fatalf("meta vídeo: %+v", meta)
	}
	gif := &waE2E.VideoMessage{GifPlayback: proto.Bool(true), DirectPath: proto.String("/g")}
	if m := mustNew(t, dm(&waE2E.Message{VideoMessage: gif})); m.Type != model.TypeGIF {
		t.Fatalf("gif: %v", m.Type)
	}
}

func TestConvertAudioVoice(t *testing.T) {
	wf := make([]byte, 64)
	wf[10] = 80
	voice := &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(7), Waveform: wf,
		Mimetype: proto.String("audio/ogg; codecs=opus"), DirectPath: proto.String("/a")}
	m := mustNew(t, dm(&waE2E.Message{AudioMessage: voice}))
	if m.Type != model.TypeVoice || m.Duration != 7 || len(m.Waveform) != 64 || m.Waveform[10] != 80 {
		t.Fatalf("voz: %+v", m)
	}
	meta, _ := decodeMeta(m.MediaMeta)
	if !meta.PTT || meta.GetMediaType() != whatsmeow.MediaAudio {
		t.Fatalf("meta voz: %+v", meta)
	}
	m = mustNew(t, dm(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Seconds: proto.Uint32(200), DirectPath: proto.String("/a")}}))
	if m.Type != model.TypeAudio || m.Waveform != nil {
		t.Fatalf("áudio: %+v", m)
	}
}

func TestConvertDocumentWithCaption(t *testing.T) {
	doc := &waE2E.DocumentMessage{FileName: proto.String("nota.pdf"), Caption: proto.String("segue"),
		Mimetype: proto.String("application/pdf"), FileLength: proto.Uint64(2048), DirectPath: proto.String("/d")}
	m := mustNew(t, dm(&waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{DocumentMessage: doc}}}))
	if m.Type != model.TypeDocument || m.FileName != "nota.pdf" || m.Text != "segue" || m.FileSize != 2048 {
		t.Fatalf("documento: %+v", m)
	}
	if previewText(m) != "nota.pdf" {
		t.Fatalf("prévia doc: %q", previewText(m))
	}
}

func TestConvertSticker(t *testing.T) {
	st := &waE2E.StickerMessage{IsAnimated: proto.Bool(true), Width: proto.Uint32(512), Height: proto.Uint32(512), DirectPath: proto.String("/s")}
	m := mustNew(t, dm(&waE2E.Message{StickerMessage: st}))
	if m.Type != model.TypeSticker || m.Mime != "image/webp" || m.Width != 512 || m.Extra == "" {
		t.Fatalf("figurinha: %+v", m)
	}
	meta, _ := decodeMeta(m.MediaMeta)
	if !meta.Animated || meta.GetMediaType() != whatsmeow.MediaImage {
		t.Fatalf("meta figurinha: %+v", meta)
	}
}

func TestConvertLocation(t *testing.T) {
	loc := &waE2E.LocationMessage{DegreesLatitude: proto.Float64(-23.5), DegreesLongitude: proto.Float64(-46.6),
		Name: proto.String("Paulista"), Address: proto.String("Av. Paulista")}
	m := mustNew(t, dm(&waE2E.Message{LocationMessage: loc}))
	var ex locExtra
	if m.Type != model.TypeLocation || json.Unmarshal([]byte(m.Extra), &ex) != nil || ex.Lat != -23.5 || ex.Lng != -46.6 || ex.Name != "Paulista" || ex.Address != "Av. Paulista" {
		t.Fatalf("localização: %+v %s", m, m.Extra)
	}
	live := mustNew(t, dm(&waE2E.Message{LiveLocationMessage: &waE2E.LiveLocationMessage{DegreesLatitude: proto.Float64(1)}}))
	if live.Type != model.TypeLocation {
		t.Fatalf("localização ao vivo")
	}
}

// O convite de grupo guarda o que é preciso para aceitá-lo: grupo, código e validade.
func TestConvertGroupInvite(t *testing.T) {
	m := mustNew(t, dm(&waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{
		GroupJID: proto.String(tGroup.String()), InviteCode: proto.String("abc123"), InviteExpiration: proto.Int64(1800000000),
		GroupName: proto.String("Turma"), Caption: proto.String("Venha!"),
	}}))
	if m.Type != model.TypeText || m.Text != "Convite para o grupo “Turma”\nVenha!" {
		t.Fatalf("texto: %v %q", m.Type, m.Text)
	}
	var ex struct {
		Invite struct {
			Group, Code, Name, Caption string
			Exp                        int64
		}
	}
	if err := json.Unmarshal([]byte(m.Extra), &ex); err != nil {
		t.Fatal(err)
	}
	if v := ex.Invite; v.Group != tGroup.String() || v.Code != "abc123" || v.Exp != 1800000000 || v.Name != "Turma" || v.Caption != "Venha!" {
		t.Fatalf("convite: %+v", v)
	}
}

func TestConvertContacts(t *testing.T) {
	m := mustNew(t, dm(&waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Zé"), Vcard: proto.String("BEGIN:VCARD")}}))
	var ce contactsExtra
	if m.Type != model.TypeContact || json.Unmarshal([]byte(m.Extra), &ce) != nil || len(ce.Contacts) != 1 || ce.Contacts[0].Name != "Zé" {
		t.Fatalf("contato: %+v", m)
	}
	arr := &waE2E.ContactsArrayMessage{Contacts: []*waE2E.ContactMessage{
		{DisplayName: proto.String("A"), Vcard: proto.String("v1")}, {DisplayName: proto.String("B"), Vcard: proto.String("v2")}}}
	m = mustNew(t, dm(&waE2E.Message{ContactsArrayMessage: arr}))
	if json.Unmarshal([]byte(m.Extra), &ce) != nil || len(ce.Contacts) != 2 || m.Text != "2 contatos" {
		t.Fatalf("contatos: %+v", m)
	}
}

func TestConvertPollAndVote(t *testing.T) {
	poll := &waE2E.PollCreationMessage{Name: proto.String("Pizza?"), SelectableOptionsCount: proto.Uint32(1),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("Sim")}, {OptionName: proto.String("Não")}}}
	m := mustNew(t, dm(&waE2E.Message{PollCreationMessageV3: poll}))
	if m.Type != model.TypePoll || m.Text != "Pizza?" {
		t.Fatalf("enquete: %+v", m)
	}
	if got := pollOptionNames(m.Extra); !reflect.DeepEqual(got, []string{"Sim", "Não"}) {
		t.Fatalf("opções: %v", got)
	}
	h := sha256.Sum256([]byte("Não"))
	extra, ok := applyVote(m.Extra, tBeto.String(), [][]byte{h[:]})
	if !ok {
		t.Fatal("applyVote")
	}
	h2 := sha256.Sum256([]byte("Sim"))
	extra, _ = applyVote(extra, tBeto.String(), [][]byte{h2[:]}) // troca o voto
	extra, _ = applyVote(extra, tAna.String(), [][]byte{h2[:]})
	var pe pollExtra
	_ = json.Unmarshal([]byte(extra), &pe)
	if pe.Max != 1 || !reflect.DeepEqual(pe.Options[0].Voters, []string{tBeto.String(), tAna.String()}) || len(pe.Options[1].Voters) != 0 {
		t.Fatalf("votos: %s", extra)
	}
	extra, _ = applyVote(extra, tAna.String(), nil) // retira o voto
	_ = json.Unmarshal([]byte(extra), &pe)
	if len(pe.Options[0].Voters) != 1 {
		t.Fatalf("retirar voto: %s", extra)
	}

	vote := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: &waCommon.MessageKey{ID: proto.String("POLL1")}}}
	p := convertEvent(dm(vote), tRes)
	if p.kind != actPollVote || p.targetID != "POLL1" {
		t.Fatalf("voto: %+v", p)
	}
}

func TestConvertActions(t *testing.T) {
	key := &waCommon.MessageKey{ID: proto.String("T1"), RemoteJID: proto.String(tAna.String())}
	p := convertEvent(dm(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key, Text: proto.String("👍")}}), tRes)
	if p.kind != actReaction || p.targetID != "T1" || p.emoji != "👍" {
		t.Fatalf("reação: %+v", p)
	}
	p = convertEvent(dm(&waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{TargetMessageKey: key}}), tRes)
	if p.kind != actEncReaction || p.targetID != "T1" {
		t.Fatalf("reação cifrada: %+v", p)
	}
	p = convertEvent(dm(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key}}), tRes)
	if p.kind != actRevoke || p.targetID != "T1" {
		t.Fatalf("revogação: %+v", p)
	}
	edit := &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key, EditedMessage: &waE2E.Message{Conversation: proto.String("corrigido")}}}}}
	p = convertEvent(dm(edit), tRes)
	if p.kind != actEdit || p.targetID != "T1" || p.msg.Text != "corrigido" {
		t.Fatalf("edição: %+v %+v", p, p.msg)
	}
	sec := &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{TargetMessageKey: key,
		SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum()}}
	if p = convertEvent(dm(sec), tRes); p.kind != actSecretEdit {
		t.Fatalf("edição cifrada: %+v", p)
	}
	// só distribuição de chave: nada a gravar
	if p = convertEvent(dm(&waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}}), tRes); p.kind != actNone {
		t.Fatalf("SKDM: %+v", p)
	}
	// protocolo de sincronização: nada a gravar
	hs := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum()}}
	if p = convertEvent(dm(hs), tRes); p.kind != actNone {
		t.Fatalf("history notif: %+v", p)
	}
}

func TestConvertSystemAndUnsupported(t *testing.T) {
	call := &waE2E.Message{CallLogMesssage: &waE2E.CallLogMessage{IsVideo: proto.Bool(true), CallOutcome: waE2E.CallLogMessage_MISSED.Enum()}}
	if m := mustNew(t, dm(call)); m.Type != model.TypeSystem || m.Text != "Chamada de vídeo perdida" {
		t.Fatalf("chamada: %+v", m)
	}
	eph := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(), EphemeralExpiration: proto.Uint32(604800)}}
	if m := mustNew(t, dm(eph)); m.Type != model.TypeSystem || m.Text != "Ana ativou as mensagens temporárias (7 dias)" {
		t.Fatalf("temporárias: %q", m.Text)
	}
	btn := &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{}}
	if m := mustNew(t, dm(btn)); m.Type != model.TypeUnsupported {
		t.Fatalf("não suportada: %+v", m)
	}
	mine := dm(btn)
	mine.Info.IsFromMe = true
	if p := convertEvent(mine, tRes); p.kind != actNone {
		t.Fatalf("não suportada minha virou mensagem: %+v", p.msg)
	}
}

// alguém enviou o histórico do grupo a um participante novo: linha de sistema, sem "não suportada".
func TestConvertSharedHistory(t *testing.T) {
	md := func(to ...string) *waE2E.MessageHistoryMetadata {
		return &waE2E.MessageHistoryMetadata{HistoryReceivers: to, MessageCount: proto.Int64(40)}
	}
	notice := func(m *waE2E.MessageHistoryMetadata) *waE2E.Message {
		return &waE2E.Message{MessageHistoryNotice: &waE2E.MessageHistoryNotice{MessageHistoryMetadata: m}}
	}
	bundle := &waE2E.Message{MessageHistoryBundle: &waE2E.MessageHistoryBundle{MessageHistoryMetadata: md(tLID.String())}}
	for _, c := range []struct {
		msg  *waE2E.Message
		want string
	}{
		{notice(md(tLID.String())), "Ana enviou o histórico de mensagens para Beto"},
		{bundle, "Ana enviou o histórico de mensagens para Beto"},
		{notice(nil), "Ana enviou o histórico de mensagens"},
		{notice(md(tMe.String())), "Ana enviou o histórico de mensagens para você. Veja essas mensagens no celular."},
	} {
		if m := mustNew(t, grp(tAna, c.msg)); m.Type != model.TypeSystem || m.Text != c.want {
			t.Errorf("histórico compartilhado: %s %q, esperado %q", m.Type, m.Text, c.want)
		}
	}
	mine := grp(tMe, notice(md(tBeto.String())))
	mine.Info.IsFromMe = true
	if m := mustNew(t, mine); m.Text != "Você enviou o histórico de mensagens para Beto" {
		t.Errorf("enviado por mim: %q", m.Text)
	}
}

// a cópia em HD de uma foto já enviada não vira mensagem; outra mídia associada aparece normal.
func TestConvertAssociatedChild(t *testing.T) {
	child := func(k waE2E.MessageAssociation_AssociationType) *waE2E.Message {
		return &waE2E.Message{
			AssociatedChildMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("foto")}}},
			MessageContextInfo:     &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{AssociationType: k.Enum()}}}
	}
	for _, k := range []waE2E.MessageAssociation_AssociationType{waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD,
		waE2E.MessageAssociation_ORIGINAL_IMAGE_DUAL_UPLOAD, waE2E.MessageAssociation_MOTION_PHOTO} {
		if p := convertEvent(dm(child(k)), tRes); p.kind != actNone {
			t.Fatalf("%v virou mensagem: %+v", k, p.msg)
		}
		in := child(k)
		in.AssociatedChildMessage.Message.MessageContextInfo, in.MessageContextInfo = in.MessageContextInfo, nil
		if p := convertEvent(dm(in), tRes); p.kind != actNone {
			t.Fatalf("%v (associação interna) virou mensagem", k)
		}
	}
	if m := mustNew(t, dm(child(waE2E.MessageAssociation_MEDIA_ALBUM))); m.Type != model.TypeImage || m.Text != "foto" {
		t.Fatalf("álbum: %+v", m)
	}
}

func TestConvertLIDNormalization(t *testing.T) {
	// conversa em LID com mapeamento conhecido vira número
	evt := &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tLID, Sender: tLID}, ID: "L1", Timestamp: tTS},
		RawMessage: &waE2E.Message{Conversation: proto.String("x")}}
	m := mustNew(t, evt.UnwrapRaw())
	if m.ChatJID != tBeto.String() || m.SenderJID != tBeto.String() || m.SenderName != "Beto" {
		t.Fatalf("LID mapeado: %+v", m)
	}
	// LID sem mapeamento, mas com SenderAlt
	other := types.NewJID("999999999999999", types.HiddenUserServer)
	evt = &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: other, Sender: other,
		SenderAlt: types.NewADJID("5511911112222", 0, 3)}, ID: "L2", Timestamp: tTS},
		RawMessage: &waE2E.Message{Conversation: proto.String("y")}}
	m = mustNew(t, evt.UnwrapRaw())
	if m.ChatJID != "5511911112222@s.whatsapp.net" || m.SenderJID != m.ChatJID {
		t.Fatalf("SenderAlt: %+v", m)
	}
	// remetente com dispositivo em grupo
	m = mustNew(t, grp(types.NewADJID("5511988887777", 0, 12), &waE2E.Message{Conversation: proto.String("z")}))
	if m.ChatJID != tGroup.String() || m.SenderJID != tAna.String() {
		t.Fatalf("grupo: %+v", m)
	}
}

func TestConvertHistoryStubsAndWebInfo(t *testing.T) {
	stub := func(st waWeb.WebMessageInfo_StubType, params ...string) *model.Message {
		evt := grp(tAna, nil)
		evt.SourceWebMsg = &waWeb.WebMessageInfo{MessageStubType: st.Enum(), MessageStubParameters: params}
		p := convertEvent(evt, tRes)
		if p.kind != actNew {
			t.Fatalf("stub %v ignorado", st)
		}
		return p.msg
	}
	cases := []struct {
		m    *model.Message
		want string
	}{
		{stub(waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD, tBeto.String(), tMe.String()), "Ana adicionou Beto e você"},
		{stub(waWeb.WebMessageInfo_GROUP_PARTICIPANT_LEAVE, tBeto.String()), "Beto saiu"},
		{stub(waWeb.WebMessageInfo_GROUP_PARTICIPANT_REMOVE, tBeto.String()), "Ana removeu Beto"},
		{stub(waWeb.WebMessageInfo_GROUP_CHANGE_SUBJECT, "Família"), "Ana mudou o nome do grupo para “Família”"},
		{stub(waWeb.WebMessageInfo_GROUP_CREATE, "Turma"), "Ana criou o grupo “Turma”"},
		{stub(waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE, tBeto.String()), "Beto entrou usando o link de convite"},
		{stub(waWeb.WebMessageInfo_CALL_MISSED_VOICE), "Chamada de voz perdida"},
	}
	for _, c := range cases {
		if c.m.Type != model.TypeSystem || c.m.Text != c.want {
			t.Errorf("stub: tipo %s texto %q, queria %q", c.m.Type, c.m.Text, c.want)
		}
	}
	if m := stub(waWeb.WebMessageInfo_REVOKE); m.Type != model.TypeRevoked {
		t.Errorf("revoke stub: %s", m.Type)
	}
	// stub desconhecido é ignorado
	evt := grp(tAna, nil)
	evt.SourceWebMsg = &waWeb.WebMessageInfo{MessageStubType: waWeb.WebMessageInfo_E2E_ENCRYPTED.Enum()}
	if p := convertEvent(evt, tRes); p.kind != actNone {
		t.Errorf("E2E stub deveria ser ignorado")
	}

	// status, estrela e reações vindos do histórico
	evt = &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: tAna, Sender: tMe, IsFromMe: true}, ID: "H1", Timestamp: tTS},
		RawMessage: &waE2E.Message{Conversation: proto.String("antigo")}}
	evt.UnwrapRaw()
	evt.SourceWebMsg = &waWeb.WebMessageInfo{Status: waWeb.WebMessageInfo_READ.Enum(), Starred: proto.Bool(true),
		Reactions: []*waWeb.Reaction{{Key: &waCommon.MessageKey{RemoteJID: proto.String(tAna.String())}, Text: proto.String("❤️")}}}
	m := mustNew(t, evt)
	if !m.FromMe || m.Status != model.StatusRead || !m.Starred || len(m.Reactions) != 1 || m.Reactions[0].SenderJID != tAna.String() {
		t.Fatalf("webinfo: %+v", m)
	}
}

func TestPreviewOfQuoted(t *testing.T) {
	cases := map[string]*waE2E.Message{
		"texto":                  {Conversation: proto.String("texto")},
		"Mensagem de voz (0:05)": {AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(5)}},
		"Figurinha":              {StickerMessage: &waE2E.StickerMessage{}},
		"Enquete: Q":             {PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q")}},
		"Localização":            {LocationMessage: &waE2E.LocationMessage{}},
	}
	for want, msg := range cases {
		if got := previewOf(msg); got != want {
			t.Errorf("previewOf: %q, queria %q", got, want)
		}
	}
}

func TestProtoFromMetaRoundTrip(t *testing.T) {
	for _, kind := range []model.MsgType{model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeAudio, model.TypeVoice, model.TypeDocument, model.TypeSticker} {
		src := &model.Message{Type: kind, Text: "cap", Mime: "x/y", FileName: "f.bin", Duration: 3, Width: 10, Height: 20, Waveform: []byte{1, 2}}
		if kind == model.TypeVoice || kind == model.TypeSticker || kind == model.TypeAudio {
			src.Text = ""
		}
		meta := &mediaMeta{Kind: metaKind(kind), DirectPath: "/p", MediaKey: []byte{1}, FileSHA256: []byte{2}, FileEncSHA256: []byte{3}, FileLength: 77}
		msg := protoFromMeta(meta, src, &waE2E.ContextInfo{IsForwarded: proto.Bool(true)})
		var got model.Message
		if !convertContent(msg, &got, tRes) {
			t.Fatalf("%s: não convertido", kind)
		}
		if got.Type != kind || got.Text != src.Text || got.FileSize != 77 || !got.Forwarded {
			t.Errorf("%s: ida e volta %+v", kind, got)
		}
		m2, err := decodeMeta(got.MediaMeta)
		if err != nil || m2.DirectPath != "/p" || m2.FileLength != 77 || m2.Kind != meta.Kind {
			t.Errorf("%s: meta %+v %v", kind, m2, err)
		}
	}
}

func TestMediaMetaJSON(t *testing.T) {
	m := &mediaMeta{Kind: "document", DirectPath: "/d", URL: "https://x", MediaKey: []byte{1, 2}, FileSHA256: []byte{3},
		FileEncSHA256: []byte{4}, FileLength: 10, Mime: "application/pdf", KeyTimestamp: 5}
	b := encodeMeta(m)
	got, err := decodeMeta(b)
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatalf("roundtrip: %+v %v", got, err)
	}
	if encodeMeta(&mediaMeta{}) != nil {
		t.Fatal("meta vazia deveria virar nil")
	}
	if _, err := decodeMeta(nil); err == nil {
		t.Fatal("decodeMeta(nil) deveria falhar")
	}
	var _ whatsmeow.DownloadableMessage = got
	if whatsmeow.GetMediaType(got) != whatsmeow.MediaDocument {
		t.Fatalf("GetMediaType: %q", whatsmeow.GetMediaType(got))
	}
}

func TestExtFor(t *testing.T) {
	cases := map[[2]string]string{
		{"image/jpeg", ""}:              ".jpg",
		{"audio/ogg; codecs=opus", ""}:  ".ogg",
		{"application/pdf", "a.PDF"}:    ".pdf",
		{"", ""}:                        ".bin",
		{"application/zip", "x.tar.gz"}: ".gz",
	}
	for in, want := range cases {
		if got := extFor(in[0], in[1]); got != want {
			t.Errorf("extFor(%q,%q)=%q, queria %q", in[0], in[1], got, want)
		}
	}
}

func TestFormatPhone(t *testing.T) {
	cases := map[string]string{
		"5511912345678": "+55 11 91234-5678",
		"551133334444":  "+55 11 3333-4444",
		"14155551234":   "+1 415-555-1234",
		"447911123456":  "+44 7911123456",
		"123":           "+123",
		"abc":           "abc",
	}
	for in, want := range cases {
		if got := formatPhone(in); got != want {
			t.Errorf("formatPhone(%q)=%q, queria %q", in, got, want)
		}
	}
}

func TestNormalizeJID(t *testing.T) {
	look := func(l types.JID) (types.JID, bool) {
		if l.User == "111" {
			return types.NewADJID("5511900001111", 0, 0), true
		}
		return types.EmptyJID, false
	}
	cases := []struct{ in, want types.JID }{
		{types.NewADJID("5511900001111", 0, 7), types.NewJID("5511900001111", types.DefaultUserServer)},
		{types.NewJID("5511900001111", types.LegacyUserServer), types.NewJID("5511900001111", types.DefaultUserServer)},
		{types.NewJID("111", types.HiddenUserServer), types.NewJID("5511900001111", types.DefaultUserServer)},
		{types.NewJID("222", types.HiddenUserServer), types.NewJID("222", types.HiddenUserServer)},
		{tGroup, tGroup},
	}
	for _, c := range cases {
		if got := normalizeJID(c.in, look); got != c.want {
			t.Errorf("normalizeJID(%s)=%s, queria %s", c.in, got, c.want)
		}
	}
	if !normalizeJID(types.EmptyJID, look).IsEmpty() {
		t.Error("JID vazio")
	}
}

func TestLRU(t *testing.T) {
	c := newLRU[string, int](2)
	c.Put("a", 1)
	c.Put("b", 2)
	c.Get("a")
	c.Put("c", 3) // expulsa "b"
	if _, ok := c.Get("b"); ok || c.Len() != 2 {
		t.Fatal("LRU não expulsou o menos usado")
	}
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatal("LRU perdeu item recente")
	}
}

func TestVCardAndPatches(t *testing.T) {
	vc := buildVCard(model.Contact{Name: "Ana; Silva", Phone: "+55 11 98888-7777"})
	want := "BEGIN:VCARD\nVERSION:3.0\nN:;Ana, Silva;;;\nFN:Ana, Silva\nTEL;type=CELL;type=VOICE;waid=5511988887777:+55 11 98888-7777\nEND:VCARD"
	if vc != want {
		t.Fatalf("vcard:\n%s", vc)
	}
	p := buildDeleteForMe(tGroup, tAna, "ID9", false, tTS)
	idx := p.Mutations[0].Index
	if !reflect.DeepEqual(idx, []string{"deleteMessageForMe", tGroup.String(), "ID9", "0", tAna.String()}) ||
		p.Mutations[0].Value.GetDeleteMessageForMeAction().GetMessageTimestamp() != tTS.Unix() {
		t.Fatalf("patch: %v", idx)
	}
	if muteFromMillis(-1) != -1 || muteFromMillis(1765400000000) != 1765400000 {
		t.Fatal("muteFromMillis")
	}
	if muteFromHistory(1765400000) != 1765400000 || muteFromHistory(1765400000000) != 1765400000 || muteFromHistory(^uint64(0)) != -1 || muteFromHistory(0) != 0 {
		t.Fatal("muteFromHistory")
	}
}
