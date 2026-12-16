package anim

// Leitor do arquivo .was das figurinhas Lottie do WhatsApp.
//
// O que se sabe do formato (versão da whatsmeow em uso + relatos públicos; não há
// documentação oficial): a figurinha chega como StickerMessage com isLottie=true, embrulhada
// em LottieStickerMessage, e o arquivo baixado é um ZIP com a animação Lottie (JSON) em
// "animation/animation.json", ao lado de metadados. O som das figurinhas com áudio NÃO está
// aqui: vem como AudioMessage separado dentro da StickerMessage (campo "audio", 26), com
// mídia própria (ver wa/convert.go).
//
// Tudo é tratado como não confiável: tamanho do ZIP, número de entradas, tamanho
// descompactado do JSON (lido com teto, sem confiar no cabeçalho), profundidade de
// aninhamento, dimensões, taxa de quadros e duração. Imagens externas (caminho em disco)
// são recusadas: só imagens embutidas (data:).

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"whats-go/internal/i18n"
)

const (
	MaxWASBytes     = 4 << 20 // arquivo .was (ZIP)
	MaxJSONBytes    = 8 << 20 // animation.json descompactado
	maxZipEntries   = 64
	maxJSONDepth    = 128
	MaxLottieSide   = 4096 // tamanho declarado da composição
	MaxLottieFPS    = 120
	MaxLottieSecs   = 30
	maxLottieLayers = 2000
)

// ErrBadLottie: arquivo Lottie inválido ou fora dos limites.
var ErrBadLottie = errors.New("figurinha Lottie inválida ou fora dos limites")

// LottieInfo resume o cabeçalho da animação.
type LottieInfo struct {
	W, H   int
	FPS    float64
	Frames int // quadros da animação (op - ip)
}

// Seconds devolve a duração da animação.
func (i LottieInfo) Seconds() float64 { return float64(i.Frames) / i.FPS }

// IsWAS diz se o arquivo parece um .was (ZIP) ou um Lottie JSON puro.
func IsWAS(path string) bool {
	h := head(path, 4)
	return bytes.HasPrefix(h, []byte("PK\x03\x04")) || bytes.HasPrefix(bytes.TrimLeft(h, " \t\r\n"), []byte("{"))
}

func head(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b := make([]byte, n)
	k, _ := io.ReadFull(f, b)
	return b[:k]
}

// ReadWAS extrai e valida a animação Lottie de um .was (ou de um .json puro).
func ReadWAS(p string) ([]byte, LottieInfo, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, LottieInfo{}, err
	}
	if st.Size() > MaxWASBytes || st.Size() < 2 {
		return nil, LottieInfo{}, fmt.Errorf(i18n.T("%w: arquivo de %d bytes"), ErrBadLottie, st.Size())
	}
	var data []byte
	if bytes.HasPrefix(head(p, 4), []byte("PK")) {
		data, err = jsonFromZip(p)
	} else {
		data, err = readCapped(p)
	}
	if err != nil {
		return nil, LottieInfo{}, err
	}
	info, err := CheckLottie(data)
	return data, info, err
}

func readCapped(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f)
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLottie, err)
	}
	if len(b) > MaxJSONBytes {
		return nil, fmt.Errorf(i18n.T("%w: animação descompactada passa de %d MiB"), ErrBadLottie, MaxJSONBytes>>20)
	}
	return b, nil
}

// jsonFromZip procura a animação: "animation/animation.json" ou, na falta, o primeiro .json
// que não seja de metadados.
func jsonFromZip(p string) ([]byte, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLottie, err)
	}
	defer zr.Close()
	if len(zr.File) > maxZipEntries {
		return nil, fmt.Errorf(i18n.T("%w: %d entradas no ZIP"), ErrBadLottie, len(zr.File))
	}
	var pick *zip.File
	for _, f := range zr.File {
		name := strings.ToLower(f.Name)
		if name == "animation/animation.json" {
			pick = f
			break
		}
		if pick == nil && path.Ext(name) == ".json" && !strings.Contains(name, "secondary") &&
			!strings.Contains(name, "metadata") && !strings.HasSuffix(name, "/") {
			pick = f
		}
	}
	if pick == nil {
		return nil, fmt.Errorf(i18n.T("%w: ZIP sem animação JSON"), ErrBadLottie)
	}
	if pick.UncompressedSize64 > MaxJSONBytes {
		return nil, fmt.Errorf(i18n.T("%w: animação declara %d bytes"), ErrBadLottie, pick.UncompressedSize64)
	}
	rc, err := pick.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLottie, err)
	}
	defer rc.Close()
	return readLimited(rc) // o cabeçalho pode mentir: o teto vale para o que sai de fato
}

// CheckLottie valida o JSON (profundidade, cabeçalho e imagens) e devolve o resumo.
func CheckLottie(data []byte) (LottieInfo, error) {
	if d := jsonDepth(data); d > maxJSONDepth {
		return LottieInfo{}, fmt.Errorf(i18n.T("%w: aninhamento %d"), ErrBadLottie, d)
	}
	var h struct {
		FR     float64           `json:"fr"`
		IP     float64           `json:"ip"`
		OP     float64           `json:"op"`
		W      int               `json:"w"`
		H      int               `json:"h"`
		Layers []json.RawMessage `json:"layers"`
		Assets []struct {
			P string `json:"p"`
			U string `json:"u"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return LottieInfo{}, fmt.Errorf("%w: %v", ErrBadLottie, err)
	}
	frames := int(h.OP - h.IP)
	switch {
	case h.W <= 0 || h.H <= 0 || h.W > MaxLottieSide || h.H > MaxLottieSide:
		return LottieInfo{}, fmt.Errorf(i18n.T("%w: tamanho %dx%d"), ErrBadLottie, h.W, h.H)
	case h.FR <= 0 || h.FR > MaxLottieFPS:
		return LottieInfo{}, fmt.Errorf(i18n.T("%w: %g quadros/s"), ErrBadLottie, h.FR)
	case frames < 1 || float64(frames)/h.FR > MaxLottieSecs:
		return LottieInfo{}, fmt.Errorf(i18n.T("%w: %d quadros a %g/s"), ErrBadLottie, frames, h.FR)
	case len(h.Layers) == 0 || len(h.Layers) > maxLottieLayers:
		return LottieInfo{}, fmt.Errorf(i18n.T("%w: %d camadas"), ErrBadLottie, len(h.Layers))
	}
	for _, a := range h.Assets {
		// imagem: só embutida; caminho em disco seria lido pelo renderizador
		if a.P != "" && !strings.HasPrefix(a.P, "data:") {
			return LottieInfo{}, fmt.Errorf(i18n.T("%w: imagem externa %q"), ErrBadLottie, a.U+a.P)
		}
	}
	return LottieInfo{W: h.W, H: h.H, FPS: h.FR, Frames: frames}, nil
}

// jsonDepth mede o aninhamento máximo de objetos/listas (fora de strings), sem decodificar.
func jsonDepth(b []byte) int {
	depth, maxD := 0, 0
	inStr, esc := false, false
	for _, c := range b {
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
			if depth > maxD {
				maxD = depth
				if maxD > maxJSONDepth {
					return maxD
				}
			}
		case '}', ']':
			depth--
		}
	}
	return maxD
}
