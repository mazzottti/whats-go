package wa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	linkTimeout   = 8 * time.Second
	linkMaxBody   = 1 << 20 // lê no máximo 1 MB da página (as meta tags ficam no começo)
	linkMaxImage  = 1 << 20 // e no máximo 1 MB da imagem
	linkThumbSide = 160
	linkThumbMax  = 16 << 10 // miniatura de até 16 KB
	linkMaxTitle  = 200
	linkMaxDesc   = 300
)

type linkPreview struct {
	title, desc string
	thumb       []byte
}

// linkFetcher busca páginas com proteções contra SSRF. allowIP decide os destinos permitidos.
type linkFetcher struct {
	allowIP func(net.IP) bool
	client  *http.Client
}

// publicIP recusa loopback, redes privadas, link-local, CGNAT, multicast e reservados.
func publicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

var blockedNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32",
		"64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "100::/64",
	} {
		_, n, _ := net.ParseCIDR(s)
		out = append(out, n)
	}
	return out
}()

var errBlockedHost = errors.New("endereço não permitido (rede local ou reservada)")

func newLinkFetcher(allowIP func(net.IP) bool) *linkFetcher {
	f := &linkFetcher{allowIP: allowIP}
	dialer := &net.Dialer{
		Timeout: linkTimeout,
		// confere o IP já resolvido na hora de conectar (vale também para redirecionamentos e DNS rebinding)
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip4 := ip.To4(); ip4 != nil {
				ip = ip4
			}
			if !f.allowIP(ip) {
				return errBlockedHost
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                 nil, // proxy contornaria a verificação de IP
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   linkTimeout,
		ResponseHeaderTimeout: linkTimeout,
		MaxIdleConns:          2,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    false,
	}
	f.client = &http.Client{
		Timeout:   linkTimeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New(i18n.T("redirecionamentos demais"))
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New(i18n.T("redirecionamento para esquema não permitido"))
			}
			return nil
		},
	}
	return f
}

var defaultLinkFetcher = newLinkFetcher(publicIP)

// checkURL aceita só http/https com host; recusa IP literal não permitido já aqui.
func (f *linkFetcher) checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New(i18n.T("endereço inválido: só links http ou https"))
	}
	if u.User != nil {
		return nil, errors.New(i18n.T("endereço com usuário/senha não é permitido"))
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !f.allowIP(ip) {
		return nil, errBlockedHost
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		if !f.allowIP(net.IPv4(127, 0, 0, 1)) {
			return nil, errBlockedHost
		}
	}
	return u, nil
}

func (f *linkFetcher) get(ctx context.Context, u *url.URL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept) // i18n: não traduz
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9,en;q=0.5")
	// alguns sites só entregam as meta tags Open Graph a robôs de prévia conhecidos
	req.Header.Set("User-Agent", "WhatsApp/2.23 (compatible; link preview)")
	resp, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedHost) {
			return nil, errBlockedHost
		}
		return nil, fmt.Errorf(i18n.T("não foi possível abrir o link: %w"), err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf(i18n.T("o site respondeu HTTP %d"), resp.StatusCode)
	}
	return resp, nil
}

// preview busca título, descrição e miniatura (Open Graph, com recurso a <title> e description).
func (f *linkFetcher) preview(ctx context.Context, raw string) (linkPreview, error) {
	u, err := f.checkURL(raw)
	if err != nil {
		return linkPreview{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*linkTimeout)
	defer cancel()
	resp, err := f.get(ctx, u, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	if err != nil {
		return linkPreview{}, err
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if mt, _, _ := mime.ParseMediaType(ct); mt != "" && mt != "text/html" && mt != "application/xhtml+xml" {
		return linkPreview{}, errors.New(i18n.T("o link não é uma página"))
	}
	body := io.LimitReader(resp.Body, linkMaxBody)
	r, err := charset.NewReader(body, ct)
	if err != nil {
		r = body
	}
	meta := parseMeta(r)
	p := linkPreview{
		title: clip(firstNonEmpty(meta["og:title"], meta["twitter:title"], meta["title"]), linkMaxTitle),
		desc:  clip(firstNonEmpty(meta["og:description"], meta["twitter:description"], meta["description"]), linkMaxDesc),
	}
	if p.title == "" && p.desc == "" {
		return linkPreview{}, errors.New(i18n.T("a página não tem título nem descrição"))
	}
	if img := firstNonEmpty(meta["og:image"], meta["og:image:url"], meta["twitter:image"]); img != "" {
		if iu, err := resp.Request.URL.Parse(img); err == nil {
			if th, err := f.thumb(ctx, iu.String()); err == nil {
				p.thumb = th
			}
		}
	}
	return p, nil
}

func (f *linkFetcher) thumb(ctx context.Context, raw string) ([]byte, error) {
	u, err := f.checkURL(raw)
	if err != nil {
		return nil, err
	}
	resp, err := f.get(ctx, u, "image/jpeg,image/png,image/gif,image/*;q=0.5")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, linkMaxImage+1))
	if err != nil {
		return nil, err
	}
	if len(data) > linkMaxImage {
		return nil, errors.New(i18n.T("imagem grande demais"))
	}
	return smallJPEG(data, linkThumbSide, linkThumbMax)
}

// parseMeta lê o <head> e devolve meta tags (property/name em minúsculas) e "title".
func parseMeta(r io.Reader) map[string]string {
	out := map[string]string{}
	z := html.NewTokenizer(r)
	inTitle := false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return out
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "body":
				return out
			case "title":
				inTitle = tt == html.StartTagToken
			case "meta":
				var key, content string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					switch strings.ToLower(string(k)) {
					case "property", "name":
						if key == "" || strings.HasPrefix(strings.ToLower(string(v)), "og:") {
							key = strings.ToLower(strings.TrimSpace(string(v)))
						}
					case "content":
						content = strings.TrimSpace(string(v))
					}
				}
				if key != "" && content != "" {
					if _, ok := out[key]; !ok {
						out[key] = content
					}
				}
			}
		case html.TextToken:
			if inTitle {
				if _, ok := out["title"]; !ok {
					out["title"] = strings.TrimSpace(string(z.Text()))
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "title":
				inTitle = false
			case "head":
				return out
			}
		}
	}
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// clip limpa espaços e corta em n caracteres.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// LinkPreview busca título/descrição/miniatura de uma URL. O resultado fica num cache pequeno:
// SendText usa a prévia automaticamente se o texto enviado contiver essa mesma URL.
func (c *Client) LinkPreview(ctx context.Context, rawURL string) (string, string, []byte, error) {
	return c.linkPreviewWith(ctx, defaultLinkFetcher, rawURL)
}

func (c *Client) linkPreviewWith(ctx context.Context, f *linkFetcher, rawURL string) (string, string, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(rawURL)
	if _, err := f.checkURL(key); err != nil {
		return "", "", nil, err // valida antes do cache
	}
	if p, ok := c.x.previews.Get(key); ok {
		return p.title, p.desc, p.thumb, nil
	}
	p, err := f.preview(ctx, key)
	if err != nil {
		return "", "", nil, err
	}
	c.x.previews.Put(key, p)
	return p.title, p.desc, p.thumb, nil
}

var urlRe = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'` + "`" + `]+`)

// firstURL devolve a primeira URL http(s) do texto, sem pontuação final.
func firstURL(text string) string {
	u := urlRe.FindString(text)
	return strings.TrimRight(u, ".,;:!?)]}»”'")
}

// textWithCachedPreview usa a prévia já buscada pela UI (LinkPreview) se o texto contiver a URL.
func (c *Client) textWithCachedPreview(m *model.Message, text string, ci *waE2E.ContextInfo) *waE2E.Message {
	u := firstURL(text)
	if u == "" {
		return textMessage(text, ci)
	}
	p, ok := c.x.previews.Get(u)
	if !ok {
		return textMessage(text, ci)
	}
	return previewMessage(m, text, u, p.title, p.desc, p.thumb, ci)
}

// previewMessage monta o texto com prévia de link e preenche Extra/Thumb do modelo como na recepção.
func previewMessage(m *model.Message, text, u, title, desc string, thumb []byte, ci *waE2E.ContextInfo) *waE2E.Message {
	thumb = smallThumb(thumb)
	title, desc = clip(title, linkMaxTitle), clip(desc, linkMaxDesc)
	m.Extra = mustJSON(map[string]any{"link": map[string]string{"url": u, "title": title, "desc": desc}})
	m.Thumb = thumb
	x := &waE2E.ExtendedTextMessage{
		Text: proto.String(text), MatchedText: proto.String(u), Title: proto.String(title),
		Description: proto.String(desc), PreviewType: waE2E.ExtendedTextMessage_NONE.Enum(), ContextInfo: ci,
	}
	if len(thumb) > 0 {
		x.JPEGThumbnail = thumb
	}
	return &waE2E.Message{ExtendedTextMessage: x}
}

// SendTextWithPreview envia texto com prévia de link já obtida (por exemplo com LinkPreview).
// Extra ao contrato model.Extras: SendOpts não tem campo para a prévia. Se o texto não tiver URL
// http(s), envia como texto comum. thumb deve ser JPEG pequeno (acima de 64 KB é descartado).
func (c *Client) SendTextWithPreview(chatJID, text string, o model.SendOpts, title, desc string, thumb []byte) error {
	u := firstURL(text)
	if u == "" || (strings.TrimSpace(title) == "" && strings.TrimSpace(desc) == "") {
		return c.SendText(chatJID, text, o)
	}
	cli, err := c.sendWA()
	if err != nil {
		return err
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New(i18n.T("texto vazio"))
	}
	m, ci := c.newOutgoing(cli, chat, o)
	m.Type, m.Text = model.TypeText, text
	return c.sendTracked(cli, chat, m, previewMessage(m, text, u, title, desc, thumb, ci))
}
