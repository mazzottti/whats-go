# Whats-Go

Cliente de WhatsApp nativo para Linux em Go e GTK 4. Visão geral, estrutura, compilação, testes e
padrão de versões e tags: [README.md](README.md).

## Regras

- Responda em português do Brasil. Código, comentários e textos da interface também.
- Memória baixa e estável é prioridade: meça antes e depois de função nova, sem código redundante nem
  biblioteca desnecessária.
- Sem envio em massa nem automação de mensagens.
- Sem logotipo, ícones ou arte oficiais do WhatsApp.

## Código

- Compile e teste sempre com `-tags sqlite_fts5`.
- `internal/wa` e `internal/store` não importam GTK; a interface os usa pelos contratos de
  `internal/model`.
- Mudança no banco é uma migração nova em `internal/store`; nunca altere uma já publicada.
- `internal/ui/style.css` é um template Go: campo que não existe em `theme.go` derruba o app ao abrir.
- Texto, ícones e contadores novos ficam centralizados no seu espaço.

## Testes

- Use sempre `--demo`, com `XDG_DATA_HOME` e `XDG_CACHE_HOME` temporários. Nunca teste com a conta ou
  os dados reais.
- Função nova na interface ganha verificação em `--selftest-ui`.
