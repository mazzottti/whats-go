**Português** · [English](README.en.md)

<div align="center">

<img src="docs/readme/banner.svg" width="100%" alt="Whats-Go: WhatsApp no Linux/Windows, feito em Go e GTK 4, sem um navegador embutido">

**WhatsApp leve e nativo, feito para gastar pouca memória.**
Fala direto com o WhatsApp como aparelho vinculado, sem abrir o WhatsApp Web
e sem navegador embutido: só uma janela GTK e um arquivo SQLite.

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![GTK](https://img.shields.io/badge/GTK-4-4A86CF?logo=gtk&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-FTS5-003B57?logo=sqlite&logoColor=white)
![whatsmeow](https://img.shields.io/badge/protocolo-whatsmeow-7c3aed)
![Whisper](https://img.shields.io/badge/transcri%C3%A7%C3%A3o-whisper.cpp-f59e0b)
![Ubuntu](https://img.shields.io/badge/Ubuntu-.deb-E95420?logo=ubuntu&logoColor=white)
![Fedora](https://img.shields.io/badge/Fedora-.rpm-51A2DA?logo=fedora&logoColor=white)
![Windows](https://img.shields.io/badge/Windows-planejado-6b7280)
![licença](https://img.shields.io/badge/licen%C3%A7a-Apache%202.0-6b7280)

<img src="docs/readme/tour.webp" width="92%" alt="Telas do Whats-Go: conversa, não lidas, figurinhas, eventos e etiquetas, tarefas, nota do contato, tema escuro e tema azul">

</div>

## O que ele faz

| Área | O que entrega |
| --- | --- |
| **Conversas** | texto, mídia, documentos, áudio, enquetes, reações, citações, edição e encaminhamento; fixar no topo e guardar mensagem temporária; abre na primeira mensagem não lida |
| **Organização** | etiquetas coloridas com filtro na lista e nota particular sobre cada contato |
| **Eventos** | convite com data e local, com resposta Vou, Talvez ou Não vou |
| **Grupos** | criação, convite e administração, menções e **responder em particular** a uma mensagem do grupo |
| **Figurinhas** | recentes, favoritas, mais usadas e recebidas, incluindo as do celular; as animadas só gastam processador quando estão visíveis |
| **Transcrição de áudio** | feita no próprio computador, sem mandar o áudio para nenhum serviço |
| **Tarefas** | transforma uma mensagem em tarefa, com comentário, prazo e anotações (texto, checklist, imagem e código), guardadas só no computador |
| **Corretor ortográfico** | português e inglês, com sugestões no botão direito |
| **Status** | ver e publicar |
| **Aparência** | temas claro e escuro, destaque verde ou azul e papel de parede com símbolos de distros Linux |
| **Idioma** | interface em português e inglês, escolhida pelo sistema ou fixa em Configurações › Idioma |

Não faz chamadas de voz ou vídeo (só pode recusá-las, se você ligar essa opção), e não tem envio em massa nem automação de
mensagens.

## Memória

É o motivo de o projeto existir. Valores medidos na mesma máquina:

| Situação | Memória |
| --- | --- |
| Cliente anterior, em Electron, 50 s depois de abrir | cerca de 1,1 GB, somando os processos |
| Whats-Go em uso, com conta real | 141 MiB (RSS) |
| Whats-Go no autoteste, só a lista de conversas | 113 MiB (RSS) |

Para ficar assim: as mensagens são lidas do disco em páginas, a conversa
mantém um número limitado de linhas na tela, trocar de conversa libera a
anterior e a mídia fica em cache no disco, com teto de tamanho.

## Como é feito

| Camada | Tecnologia | Por quê |
| --- | --- | --- |
| Linguagem | [Go](https://go.dev) | a biblioteca madura do protocolo é em Go; um binário só |
| Protocolo | [whatsmeow](https://github.com/tulir/whatsmeow) | conecta como aparelho vinculado, por QR code ou código |
| Interface | [GTK 4](https://gtk.org) com [gotk4](https://github.com/diamondburned/gotk4) | nativa, sem webview |
| Dados | [SQLite](https://sqlite.org) com FTS5 | histórico e busca em disco, lidos sob demanda |
| Transcrição | [whisper.cpp](https://github.com/ggml-org/whisper.cpp) | roda local: placa de vídeo (Vulkan), NPU (OpenVINO, opcional) ou processador |
| Corretor | dicionários Hunspell em índice [vellum](https://github.com/blevesearch/vellum) | lido direto do disco, ocupa poucos MB |
| Figurinhas | libwebp e rlottie (opcional) | um quadro decodificado por vez |
| Áudio e vídeo | FFmpeg e GStreamer | gravação, conversão e reprodução |

## Conteúdo

```
cmd/whats-go/          ponto de entrada e opções de linha de comando
internal/
  model/               contratos entre as camadas
  wa/                  conexão com o WhatsApp: eventos, envio e download
  store/               SQLite: conversas, mensagens, tarefas e migrações
  ui/                  interface GTK 4
  media/               cache em disco, áudio e transcrição
  anim/                figurinhas animadas
  spell/               corretor ortográfico
  demo/                dados fictícios para desenvolver sem conta
packaging/             geração dos pacotes .deb e .rpm
scripts/               whisper.cpp, modelo de transcrição e dicionários
```

## Instalar

Baixe o pacote em [Releases](https://github.com/mazzottti/whats-go/releases) e
instale:

| Sistema | Situação | Como instalar |
| --- | --- | --- |
| **Ubuntu** e derivados | disponível | `sudo apt install ./whats-go_<versão>_amd64.deb` |
| **Fedora** | experimental | `sudo dnf install ./whats-go-<versão>-1.x86_64.rpm` |
| **Windows** | planejado | ainda sem instalador |

Os pacotes de Linux são feitos para as versões atuais das distros (glibc 2.43
ou mais nova).

Abra o **Whats-Go** pelo menu e leia o QR code em *Aparelhos conectados*, no
celular. Atualizar é instalar o pacote novo por cima: conversas e pareamento
continuam.

A biblioteca das figurinhas Lottie (rlottie) é instalada junto. Se ela não
estiver disponível, o app funciona normalmente e só essas figurinhas
ficam paradas.

| O quê | Onde fica |
| --- | --- |
| Conversas e sessão | `~/.local/share/whatsapp-linux/` |
| Cache | `~/.cache/whatsapp-linux/` |

## Compilar

Em Ubuntu ou Debian, com Go 1.27:

```bash
sudo apt install build-essential pkg-config libgtk-4-dev libgirepository1.0-dev libwebp-dev
go build -tags sqlite_fts5 -o bin/whats-go ./cmd/whats-go
```

A primeira compilação demora, por causa das ligações do GTK. Para abrir com
dados fictícios, sem conta e sem rede:

```bash
bin/whats-go --demo
```

Para gerar o pacote completo:

```bash
scripts/build-whisper.sh                        # transcrição
scripts/fetch-whisper-model.sh medium-q5_0      # modelo, cerca de 514 MiB
scripts/build-spell-dicts.sh                    # corretor
packaging/build-deb.sh                          # gera o .deb em dist/
packaging/build-rpm.sh                          # gera o .rpm com os mesmos arquivos
```

`packaging/build-deb.sh --sem-modelo` gera um pacote pequeno, sem o modelo de
transcrição.

### Testes

```bash
go test -tags sqlite_fts5 ./internal/...
bin/whats-go --demo --selftest-ui         # executa as ações da interface
bin/whats-go --demo --selftest            # mede a memória tela a tela
```

## Versões e tags

Cada versão publicada é uma tag `vMAIOR.MENOR.CORREÇÃO`, como `v0.6.2`:

| Parte | Quando sobe | Exemplo |
| --- | --- | --- |
| **MAIOR** | mudança que quebra dados ou uso de versões anteriores | `v0.9.3` → `v1.0.0` |
| **MENOR** | função nova | `v0.6.2` → `v0.7.0` |
| **CORREÇÃO** | conserto ou ajuste, sem função nova | `v0.6.1` → `v0.6.2` |

O repositório tem duas proteções:

| Regra | Vale para | O que impede |
| --- | --- | --- |
| `Proteger main` | branch padrão (`master`) | apagar, reescrever o histórico e alterar sem pull request com uma aprovação; só o dono pode dispensar a aprovação, e apenas em pull request |
| `proteger-versoes` | tags `v*` | mover, sobrescrever e apagar, **sem exceção para ninguém** |

Por isso uma tag publicada é definitiva. Se saiu errada, a correção é uma
versão nova, nunca a mesma tag de novo.

Para publicar:

1. Atualize a versão em `packaging/build-deb.sh`, `packaging/build-rpm.sh`,
   `packaging/build-deb-npu.sh` e `cmd/whats-go/main.go` (este com o
   sufixo `-dev`).
2. Rode os testes e gere os pacotes.
3. Leve a mudança para a `master` por pull request.
4. Com a `master` atualizada, crie a tag anotada e envie **só ela**:

   ```bash
   git switch master && git pull
   git tag -a v1.1.1 -m "Whats-Go 1.1.1"
   git push origin v1.1.1
   ```

5. Crie a release a partir da tag e anexe o `.deb` e o `.rpm`. Os compilados ficam na
   release, nunca no repositório (`dist/` e `bin/` estão no `.gitignore`).

A tag leva o `v`; o pacote e a tela Sobre mostram só o número. Não use
`git push --tags`: ele envia toda tag `v*` local, até as de teste, e depois
não há como apagar.

## Licenças

O Whats-Go é distribuído sob a [Apache 2.0](LICENSE). whatsmeow e gotk4 usam
a MPL 2.0; whisper.cpp, a MIT. As licenças dos dicionários acompanham o
pacote, em `/usr/share/doc/whats-go/dicionarios/`.

O mascote do ícone é um desenho próprio, inspirado no
[Go Gopher](https://go.dev/blog/gopher) de Renée French, licenciado sob
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

Projeto independente, sem vínculo com o WhatsApp ou a Meta.

<div align="center">

Criado por [@mazzottti](https://github.com/mazzottti)

</div>
