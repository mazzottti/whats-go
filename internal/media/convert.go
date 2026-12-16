package media

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// ---------------------------------------------------------------------------
// Probe

type ffprobeOut struct {
	Streams []struct {
		CodecType    string `json:"codec_type"`
		CodecName    string `json:"codec_name"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		Duration     string `json:"duration"`
		SideDataList []struct {
			Rotation float64 `json:"rotation"`
		} `json:"side_data_list"`
		Tags struct {
			Rotate string `json:"rotate"`
		} `json:"tags"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
}

func probeRaw(ctx context.Context, path string) (*ffprobeOut, error) {
	out, err := run(ctx, "ffprobe", "-v", "error", "-of", "json", "-show_format", "-show_streams", "--", path)
	if err != nil {
		return nil, err
	}
	var p ffprobeOut
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	return &p, nil
}

// sniffMime: pela extensão; se não houver, pelo conteúdo.
func sniffMime(path string) string {
	if m := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); m != "" {
		return m
	}
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	return http.DetectContentType(buf[:n])
}

func parseDur(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// Probe lê tamanho, mime, dimensões e duração. Arquivos que o ffprobe não entende
// (pdf, zip...) devolvem só Mime e Size, sem erro.
func (t *Tools) Probe(path string) (model.MediaInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return model.MediaInfo{}, err
	}
	info := model.MediaInfo{Size: st.Size(), Mime: sniffMime(path)}
	ctx, cancel := context.WithTimeout(context.Background(), 30e9)
	defer cancel()
	p, err := probeRaw(ctx, path)
	if err != nil {
		if errors.Is(err, ErrNoFFmpeg) {
			return info, err
		}
		return info, nil
	}
	dur := parseDur(p.Format.Duration)
	var hasVideo, hasOpus bool
	for _, s := range p.Streams {
		switch s.CodecType {
		case "video":
			if hasVideo {
				continue
			}
			hasVideo = true
			info.Width, info.Height = s.Width, s.Height
			rot := 0.0
			if len(s.SideDataList) > 0 {
				rot = s.SideDataList[0].Rotation
			} else if s.Tags.Rotate != "" {
				rot, _ = strconv.ParseFloat(s.Tags.Rotate, 64)
			}
			if r := int(math.Abs(rot)) % 180; r == 90 {
				info.Width, info.Height = info.Height, info.Width
			}
		case "audio":
			hasOpus = hasOpus || s.CodecName == "opus"
		}
		if dur == 0 {
			dur = parseDur(s.Duration)
		}
	}
	// Imagens estáticas não têm duração útil.
	if strings.HasPrefix(info.Mime, "image/") && p.Format.FormatName != "gif" {
		dur = 0
	}
	info.Duration = int(math.Round(dur))
	if strings.Contains(p.Format.FormatName, "ogg") && hasOpus {
		info.Mime = "audio/ogg; codecs=opus"
	}
	return info, nil
}

// ---------------------------------------------------------------------------
// Thumbnail

const thumbMaxBytes = 10 << 10

// Achata transparência sobre branco (miniatura JPEG não tem alfa).
const flattenWhite = "format=rgba,geq=r='r(X,Y)*alpha(X,Y)/255+255-alpha(X,Y)':" +
	"g='g(X,Y)*alpha(X,Y)/255+255-alpha(X,Y)':b='b(X,Y)*alpha(X,Y)/255+255-alpha(X,Y)':a=255"

// Thumbnail gera JPEG com lado maior <= 100 px e < 10 KB (imagem, vídeo, gif, webp animado).
func (t *Tools) Thumbnail(path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60e9)
	defer cancel()
	return t.thumbnail(ctx, path, 100)
}

func (t *Tools) thumbnail(ctx context.Context, path string, side int) ([]byte, error) {
	src, pre, cleanup, err := t.stillSource(path)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	for _, q := range []int{5, 9, 14, 20, 31} {
		vf := pre + fmt.Sprintf("scale=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))',%s,format=yuvj420p", side, side, flattenWhite)
		out, err := run(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
			"-i", src, "-map", "0:v:0", "-frames:v", "1", "-vf", vf,
			"-q:v", strconv.Itoa(q), "-f", "mjpeg", "-map_metadata", "-1", "pipe:1")
		if err != nil {
			return nil, err
		}
		if len(out) == 0 {
			return nil, errors.New(i18n.T("media: miniatura vazia"))
		}
		if len(out) < thumbMaxBytes {
			return out, nil
		}
	}
	if side > 48 {
		return t.thumbnail(ctx, path, side*2/3)
	}
	return nil, errors.New(i18n.T("media: miniatura grande demais"))
}

// stillSource devolve um arquivo que o ffmpeg consegue decodificar: para webp animado,
// extrai o primeiro quadro para tmp/ (o decoder webp do ffmpeg não lê animação).
// pre é um prefixo de filtro que recoloca o quadro na tela (canvas) original.
func (t *Tools) stillSource(path string) (src, pre string, cleanup func(), err error) {
	nop := func() {}
	fr, ok, err := webpFirstFrame(path)
	if err != nil || !ok {
		return path, "", nop, nil // não é webp animado (ou ilegível): usa o original
	}
	tmp, err := t.tmpFile("frame", ".webp")
	if err != nil {
		return "", "", nop, err
	}
	if err := os.WriteFile(tmp, fr.data, 0o600); err != nil {
		os.Remove(tmp)
		return "", "", nop, err
	}
	if fr.canvasW >= fr.x+fr.w && fr.canvasH >= fr.y+fr.h && (fr.canvasW != fr.w || fr.canvasH != fr.h) {
		pre = fmt.Sprintf("format=rgba,pad=%d:%d:%d:%d:color=black@0,", fr.canvasW, fr.canvasH, fr.x, fr.y)
	}
	return tmp, pre, func() { os.Remove(tmp) }, nil
}

type webpFrame struct {
	data             []byte // webp estático com o quadro
	w, h, x, y       int    // tamanho e posição do quadro
	canvasW, canvasH int
}

func u24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// webpFirstFrame: se path for webp animado (VP8X com ANMF), monta um webp estático
// com o primeiro quadro. ok=false se não for webp animado.
func webpFirstFrame(path string) (*webpFrame, bool, error) {
	var cw, ch int
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return nil, false, nil
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WEBP" {
		return nil, false, nil
	}
	r := bufio.NewReader(io.LimitReader(f, 64<<20))
	for {
		var hd [8]byte
		if _, err := io.ReadFull(r, hd[:]); err != nil {
			return nil, false, nil
		}
		fourcc := string(hd[0:4])
		size := int64(binary.LittleEndian.Uint32(hd[4:8]))
		padded := size + size&1
		if fourcc != "ANMF" {
			if fourcc == "VP8 " || fourcc == "VP8L" {
				return nil, false, nil // estático simples
			}
			if fourcc == "VP8X" && size == 10 {
				var v [10]byte
				if _, err := io.ReadFull(r, v[:]); err != nil {
					return nil, false, nil
				}
				cw, ch = u24(v[4:7])+1, u24(v[7:10])+1
				continue
			}
			if _, err := io.CopyN(io.Discard, r, padded); err != nil {
				return nil, false, nil
			}
			continue
		}
		if size < 16 || size > 32<<20 {
			return nil, false, errors.New(i18n.T("webp: ANMF inválido"))
		}
		data := make([]byte, padded)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, false, err
		}
		fr := &webpFrame{x: u24(data[0:3]) * 2, y: u24(data[3:6]) * 2, canvasW: cw, canvasH: ch}
		w, h := u24(data[6:9]), u24(data[9:12]) // largura-1, altura-1
		fr.w, fr.h = w+1, h+1
		sub := data[16:size]
		hasAlpha := false
		for p := 0; p+8 <= len(sub); {
			n := int(binary.LittleEndian.Uint32(sub[p+4 : p+8]))
			if string(sub[p:p+4]) == "ALPH" || string(sub[p:p+4]) == "VP8L" {
				hasAlpha = true
			}
			p += 8 + n + n&1
		}
		// RIFF + VP8X (canvas = quadro) + sub-chunks do quadro.
		vp8x := make([]byte, 18)
		copy(vp8x, "VP8X")
		binary.LittleEndian.PutUint32(vp8x[4:], 10)
		if hasAlpha {
			vp8x[8] = 0x10
		}
		vp8x[12], vp8x[13], vp8x[14] = byte(w), byte(w>>8), byte(w>>16)
		vp8x[15], vp8x[16], vp8x[17] = byte(h), byte(h>>8), byte(h>>16)
		body := append(append([]byte("WEBP"), vp8x...), sub...)
		out := make([]byte, 8, 8+len(body))
		copy(out, "RIFF")
		binary.LittleEndian.PutUint32(out[4:], uint32(len(body)))
		fr.data = append(out, body...)
		return fr, true, nil
	}
}

// ---------------------------------------------------------------------------
// Mensagem de voz

// ToVoiceNote converte para ogg/opus mono 16 kHz (tmp/) e calcula waveform e duração.
func (t *Tools) ToVoiceNote(ctx context.Context, src string) (string, []byte, int, error) {
	dst, err := t.tmpFile("voice", ".ogg")
	if err != nil {
		return "", nil, 0, err
	}
	_, err = run(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", src, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000",
		"-c:a", "libopus", "-b:a", "24k", "-application", "voip",
		"-map_metadata", "-1", "-f", "ogg", dst)
	if err != nil {
		os.Remove(dst)
		return "", nil, 0, err
	}
	wf, dur, err := t.Waveform(ctx, dst)
	if err != nil {
		os.Remove(dst)
		return "", nil, 0, err
	}
	return dst, wf, dur, nil
}

const (
	wfRate    = 8000 // taxa do PCM usado para a waveform
	wfSamples = 64
	wfBlock   = wfRate / 20 // blocos de 50 ms
)

// Waveform decodifica o áudio em streaming (PCM s16 8 kHz via pipe) e devolve 64 amostras
// 0..100 (RMS normalizado pelo pico) e a duração em segundos. Memória: um float por 50 ms.
func (t *Tools) Waveform(ctx context.Context, path string) ([]byte, int, error) {
	cmd := command(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", path, "-map", "0:a:0", "-ac", "1", "-ar", strconv.Itoa(wfRate), "-f", "s16le", "pipe:1")
	errBuf := &tailBuffer{max: 2048}
	cmd.Stderr = errBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "not found") {
			return nil, 0, ErrNoFFmpeg
		}
		return nil, 0, err
	}
	var blocks []float64 // RMS de cada bloco de 50 ms
	var sum float64
	var n, total int
	br := bufio.NewReaderSize(stdout, 32<<10)
	var s [2]byte
	for {
		if _, err := io.ReadFull(br, s[:]); err != nil {
			break
		}
		v := float64(int16(binary.LittleEndian.Uint16(s[:]))) / 32768
		sum += v * v
		n++
		total++
		if n == wfBlock {
			blocks = append(blocks, math.Sqrt(sum/float64(n)))
			sum, n = 0, 0
		}
	}
	if n > 0 {
		blocks = append(blocks, math.Sqrt(sum/float64(n)))
	}
	if err := cmd.Wait(); err != nil {
		return nil, 0, fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(errBuf.String()))
	}
	if total == 0 {
		return nil, 0, errors.New(i18n.T("media: áudio vazio"))
	}
	dur := int(math.Round(float64(total) / wfRate))
	if dur == 0 {
		dur = 1
	}
	return reduceWaveform(blocks), dur, nil
}

// reduceWaveform agrupa os blocos em 64 colunas (média) e normaliza para 0..100.
func reduceWaveform(blocks []float64) []byte {
	cols := make([]float64, wfSamples)
	if len(blocks) == 0 {
		return make([]byte, wfSamples)
	}
	for i := range cols {
		a := i * len(blocks) / wfSamples
		b := (i + 1) * len(blocks) / wfSamples
		if b <= a {
			b = a + 1
		}
		if b > len(blocks) {
			b = len(blocks)
		}
		var s float64
		for _, v := range blocks[a:b] {
			s += v
		}
		cols[i] = s / float64(b-a)
	}
	peak := 0.0
	for _, v := range cols {
		peak = math.Max(peak, v)
	}
	out := make([]byte, wfSamples)
	if peak < 1e-4 { // silêncio
		return out
	}
	for i, v := range cols {
		out[i] = byte(math.Round(v / peak * 100))
	}
	return out
}

// ---------------------------------------------------------------------------
// MP4 e figurinha

// ToMP4 converte GIF/vídeo para mp4 h264 yuv420p, dimensões pares, faststart (tmp/).
// GIF sai sem áudio.
func (t *Tools) ToMP4(ctx context.Context, src string) (string, error) {
	p, err := probeRaw(ctx, src)
	if err != nil {
		return "", err
	}
	isGIF := strings.Contains(p.Format.FormatName, "gif") || strings.EqualFold(filepath.Ext(src), ".gif")
	hasAudio := false
	for _, s := range p.Streams {
		hasAudio = hasAudio || s.CodecType == "audio"
	}
	dst, err := t.tmpFile("video", ".mp4")
	if err != nil {
		return "", err
	}
	audio := []string{"-an"}
	if !isGIF && hasAudio {
		audio = []string{"-map", "0:a:0", "-c:a", "aac", "-b:a", "128k", "-ac", "2"}
	}
	for _, enc := range h264Encoders {
		args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", src,
			"-map", "0:v:0"}, enc...)
		args = append(args, "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
			"-map_metadata", "-1", "-movflags", "+faststart")
		args = append(append(args, audio...), "-f", "mp4", dst)
		if _, err = run(ctx, "ffmpeg", args...); err == nil {
			return dst, nil
		}
		if ctx.Err() != nil || !strings.Contains(err.Error(), "Unknown encoder") { // i18n: não traduz
			break
		}
	}
	os.Remove(dst)
	return "", err
}

// h264Encoders em ordem de preferência: o ffmpeg do Fedora não traz a libx264, só a OpenH264.
var h264Encoders = [][]string{
	{"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-profile:v", "high"},
	{"-c:v", "libopenh264", "-b:v", "2500k"},
}

const stickerMaxBytes = 100 << 10

// ToSticker converte imagem para webp 512x512 (proporção mantida, bordas transparentes),
// estático, < 100 KB. Origem animada vira o primeiro quadro.
func (t *Tools) ToSticker(ctx context.Context, src string) (string, error) {
	still, pre, cleanup, err := t.stillSource(src)
	if err != nil {
		return "", err
	}
	defer cleanup()
	dst, err := t.tmpFile("sticker", ".webp")
	if err != nil {
		return "", err
	}
	vf := pre + "format=rgba,scale=512:512:force_original_aspect_ratio=decrease," +
		"pad=512:512:(ow-iw)/2:(oh-ih)/2:color=black@0,format=yuva420p"
	for _, q := range []int{80, 65, 50, 35, 20} {
		_, err = run(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-i", still, "-map", "0:v:0", "-frames:v", "1", "-vf", vf,
			"-c:v", "libwebp", "-lossless", "0", "-quality", strconv.Itoa(q),
			"-compression_level", "6", "-map_metadata", "-1", "-f", "webp", dst)
		if err != nil {
			os.Remove(dst)
			return "", err
		}
		if st, err := os.Stat(dst); err == nil && st.Size() < stickerMaxBytes {
			return dst, nil
		}
	}
	os.Remove(dst)
	return "", errors.New(i18n.T("media: figurinha não coube em 100 KB"))
}
