#!/bin/sh
# preinst do .deb e %pre do .rpm do pacote leve, que não traz o modelo de transcrição. Se a versão
# instalada o trazia (pacote completo, ou qualquer um até a 1.2.0), o gerenciador vai apagá-lo na
# troca; aqui ele ganha antes outro nome em /var/lib/whats-go/models, onde o app também procura.
# Vale para a atualização pelo app e para a feita à mão. É um link físico, sem ocupar mais espaço;
# só com /var em outra partição é uma cópia. Nada aqui impede a instalação: se não der certo, o app
# volta a oferecer o modelo.
guarda() {
  # o whats-go-modelo da 1.3.0 é dono do arquivo e continua instalado: nada a guardar
  [ ! -e /usr/share/doc/whats-go-modelo ] || return 0
  umask 022
  for m in /usr/share/whats-go/models/ggml-*.bin; do
    d="/var/lib/whats-go/models/${m##*/}"
    [ -f "$m" ] && [ ! -L "$m" ] && [ "$(stat -c %u "$m")" = 0 ] && [ ! -e "$d" ] || continue
    mkdir -p "${d%/*}" || return 0
    rm -f "$d.parte"
    if ! ln "$m" "$d.parte"; then
      # a cópia não pode encher o disco no meio da instalação: exige 200 MB de sobra
      livre=$(df -k --output=avail "${d%/*}" | tail -n 1)
      [ "$livre" -gt $(($(stat -c %s "$m") / 1024 + 204800)) ] && cp "$m" "$d.parte" || { rm -f "$d.parte"; continue; }
    fi
    chmod 644 "$d.parte" && mv -f "$d.parte" "$d" || rm -f "$d.parte"
  done
}
guarda 2>/dev/null || true
