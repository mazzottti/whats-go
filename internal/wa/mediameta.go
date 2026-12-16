package wa

import (
	"encoding/json"
	"mime"
	"net/url"
	"path/filepath"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

// mediaMeta é o que vai serializado (JSON) em model.Message.MediaMeta:
// tudo o que é preciso para baixar a mídia depois ou reencaminhá-la sem novo upload.
type mediaMeta struct {
	Kind          string `json:"t"` // image, video, audio, document, sticker (proto de origem)
	DirectPath    string `json:"p"`
	URL           string `json:"u,omitempty"`
	MediaKey      []byte `json:"k"`
	FileSHA256    []byte `json:"s"`
	FileEncSHA256 []byte `json:"e"`
	FileLength    uint64 `json:"l"`
	Mime          string `json:"m,omitempty"`
	KeyTimestamp  int64  `json:"ts,omitempty"`
	Sidecar       []byte `json:"sc,omitempty"` // streaming sidecar (vídeo/áudio)
	Animated      bool   `json:"a,omitempty"`  // figurinha animada
	GIF           bool   `json:"g,omitempty"`  // vídeo com gifPlayback
	PTT           bool   `json:"v,omitempty"`  // mensagem de voz
	// som da figurinha com áudio: AudioMessage com mídia própria dentro da StickerMessage
	Audio *mediaMeta `json:"au,omitempty"`
}

// Métodos exigidos por whatsmeow.DownloadableMessage e whatsmeow.MediaTypeable.
// GetDirectPath: sem directPath, tira o caminho da URL completa (a whatsmeow atual só
// baixa pelo directPath; favoritas do app state podem trazer só a URL).
func (m *mediaMeta) GetDirectPath() string {
	if m.DirectPath == "" && m.URL != "" {
		if u, err := url.Parse(m.URL); err == nil && u.Path != "" && u.RawQuery != "" {
			return u.Path + "?" + u.RawQuery
		}
	}
	return m.DirectPath
}

func (m *mediaMeta) GetMediaKey() []byte      { return m.MediaKey }
func (m *mediaMeta) GetFileSHA256() []byte    { return m.FileSHA256 }
func (m *mediaMeta) GetFileEncSHA256() []byte { return m.FileEncSHA256 }
func (m *mediaMeta) GetMediaType() whatsmeow.MediaType {
	return mediaTypeFor(m.Kind)
}

var (
	_ whatsmeow.DownloadableMessage = (*mediaMeta)(nil)
	_ whatsmeow.MediaTypeable       = (*mediaMeta)(nil)
)

func mediaTypeFor(kind string) whatsmeow.MediaType {
	switch kind {
	case "image", "sticker":
		return whatsmeow.MediaImage
	case "video":
		return whatsmeow.MediaVideo
	case "audio":
		return whatsmeow.MediaAudio
	case "document":
		return whatsmeow.MediaDocument
	}
	return ""
}

func encodeMeta(m *mediaMeta) []byte {
	if m == nil || m.DirectPath == "" && m.URL == "" {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

func decodeMeta(b []byte) (*mediaMeta, error) {
	if len(b) == 0 {
		return nil, errNoMedia
	}
	var m mediaMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.DirectPath == "" && m.URL == "" {
		return nil, errNoMedia
	}
	return &m, nil
}

func metaFromImage(x *waE2E.ImageMessage) *mediaMeta {
	return &mediaMeta{Kind: "image", DirectPath: x.GetDirectPath(), URL: x.GetURL(), MediaKey: x.GetMediaKey(),
		FileSHA256: x.GetFileSHA256(), FileEncSHA256: x.GetFileEncSHA256(), FileLength: x.GetFileLength(),
		Mime: x.GetMimetype(), KeyTimestamp: x.GetMediaKeyTimestamp()}
}

func metaFromVideo(x *waE2E.VideoMessage) *mediaMeta {
	return &mediaMeta{Kind: "video", DirectPath: x.GetDirectPath(), URL: x.GetURL(), MediaKey: x.GetMediaKey(),
		FileSHA256: x.GetFileSHA256(), FileEncSHA256: x.GetFileEncSHA256(), FileLength: x.GetFileLength(),
		Mime: x.GetMimetype(), KeyTimestamp: x.GetMediaKeyTimestamp(), Sidecar: x.GetStreamingSidecar(),
		GIF: x.GetGifPlayback()}
}

func metaFromAudio(x *waE2E.AudioMessage) *mediaMeta {
	return &mediaMeta{Kind: "audio", DirectPath: x.GetDirectPath(), URL: x.GetURL(), MediaKey: x.GetMediaKey(),
		FileSHA256: x.GetFileSHA256(), FileEncSHA256: x.GetFileEncSHA256(), FileLength: x.GetFileLength(),
		Mime: x.GetMimetype(), KeyTimestamp: x.GetMediaKeyTimestamp(), Sidecar: x.GetStreamingSidecar(),
		PTT: x.GetPTT()}
}

func metaFromDocument(x *waE2E.DocumentMessage) *mediaMeta {
	return &mediaMeta{Kind: "document", DirectPath: x.GetDirectPath(), URL: x.GetURL(), MediaKey: x.GetMediaKey(),
		FileSHA256: x.GetFileSHA256(), FileEncSHA256: x.GetFileEncSHA256(), FileLength: x.GetFileLength(),
		Mime: x.GetMimetype(), KeyTimestamp: x.GetMediaKeyTimestamp()}
}

func metaFromSticker(x *waE2E.StickerMessage) *mediaMeta {
	return &mediaMeta{Kind: "sticker", DirectPath: x.GetDirectPath(), URL: x.GetURL(), MediaKey: x.GetMediaKey(),
		FileSHA256: x.GetFileSHA256(), FileEncSHA256: x.GetFileEncSHA256(), FileLength: x.GetFileLength(),
		Mime: x.GetMimetype(), KeyTimestamp: x.GetMediaKeyTimestamp(), Animated: x.GetIsAnimated()}
}

// extFor escolhe a extensão do arquivo em cache (com ponto).
func extFor(mimeType, fileName string) string {
	if e := filepath.Ext(fileName); e != "" && len(e) <= 6 {
		return strings.ToLower(e)
	}
	base := strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0])
	switch base {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/3gpp":
		return ".3gp"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4", "audio/aac", "audio/x-m4a":
		return ".m4a"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "application/pdf":
		return ".pdf"
	case "application/was": // figurinha Lottie (ZIP com a animação)
		return ".was"
	case "":
		return ".bin"
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}
