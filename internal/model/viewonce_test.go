package model

import "testing"

func TestViewOnceMark(t *testing.T) {
	m := &Message{Type: TypeImage, ViewOnce: true, Extra: `{"x":1}`, Thumb: []byte{1}, MediaMeta: []byte{2}, MediaPath: "/a"}
	if !m.IsViewOnceMedia() || m.ViewOnceOpened() {
		t.Fatal("antes de abrir")
	}
	m.MarkViewOnceOpened()
	if !m.ViewOnceOpened() || m.Thumb != nil || m.MediaMeta != nil || m.MediaPath != "" || m.Extra != `{"vo_opened":true,"x":1}` {
		t.Fatalf("depois de abrir: %+v", m)
	}
	for _, c := range []struct {
		m    Message
		want bool
	}{
		{Message{Type: TypeImage, Extra: `{"vo_opened":true}`}, false}, // não é visualização única
		{Message{Type: TypeImage, ViewOnce: true, Extra: `quebrado`}, false},
		{Message{Type: TypeImage, ViewOnce: true, FromMe: true, Status: StatusRead}, false},
		{Message{Type: TypeImage, ViewOnce: true, FromMe: true, Status: StatusPlayed}, true}, // aberta por quem recebeu
	} {
		if got := c.m.ViewOnceOpened(); got != c.want {
			t.Errorf("%+v: %v", c.m, got)
		}
	}
	if (&Message{Type: TypeUnsupported, ViewOnce: true}).IsViewOnceMedia() {
		t.Fatal("o aviso sem conteúdo não é mídia")
	}
}
