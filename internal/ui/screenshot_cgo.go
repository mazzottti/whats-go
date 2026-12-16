package ui

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdlib.h>
// #include <stdint.h>
//
// static int wm_render_png(uintptr_t widget, int w, int h, const char *path) {
//   GtkWidget *wid = GTK_WIDGET((void *)widget);
//   GtkNative *native = gtk_widget_get_native(wid);
//   if (!native) return 1;
//   GskRenderer *r = gtk_native_get_renderer(native);
//   if (!r) return 2;
//   GdkPaintable *p = gtk_widget_paintable_new(wid);
//   GtkSnapshot *s = gtk_snapshot_new();
//   gdk_paintable_snapshot(p, GDK_SNAPSHOT(s), w, h);
//   GskRenderNode *node = gtk_snapshot_free_to_node(s);
//   g_object_unref(p);
//   if (!node) return 3;
//   graphene_rect_t vp = GRAPHENE_RECT_INIT(0, 0, w, h);
//   GdkTexture *t = gsk_renderer_render_texture(r, node, &vp);
//   gsk_render_node_unref(node);
//   if (!t) return 4;
//   gboolean ok = gdk_texture_save_to_png(t, path);
//   g_object_unref(t);
//   return ok ? 0 : 5;
// }
import "C"

import (
	"fmt"
	"unsafe"
)

// renderWidgetPNG desenha o widget (janela) numa textura e grava como PNG.
func renderWidgetPNG(widget uintptr, w, h int, path string) error {
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	if rc := C.wm_render_png(C.uintptr_t(widget), C.int(w), C.int(h), cp); rc != 0 {
		return fmt.Errorf("falha ao renderizar (código %d)", int(rc))
	}
	return nil
}
