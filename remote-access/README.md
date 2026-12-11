# Comodoro Monitoramento: acesso remoto por assinatura

Cada loja (cliente) tem o **próprio servidor local**, que grava as câmeras 24h
com detecção por IA. A **VPS** serve só como ponte para acessar esse servidor
de fora da loja. Dentro da loja o acesso é **direto**, sem passar pela VPS.

```
            LOJA (rede interna, pode estar atrás de CGNAT)            VPS (Linux)
 ┌───────────────────────────────────────────────────────┐   ┌──────────────────────────┐
 │ câmeras IP ──RTSP──> Frigate (grava 24h, IA)  :8971   │   │ Caddy  :443 (HTTPS)       │
 │                         ▲                             │   │   │ forward_auth          │
 │ celular/PC na loja ─────┘ acesso DIRETO, sem VPS      │   │   ▼                       │
 │                                                       │   │ gatekeeper (assinaturas)  │
 │ agente (frpc) ══ túnel de SAÍDA TLS ═════════════════════>│ frps   :7000              │
 └───────────────────────────────────────────────────────┘   └──────────────────────────┘
                                                                    ▲
                                       dono fora da loja ──HTTPS── loja1.monitoramentocomodoro.codex.app.br
```

Pontos importantes:

- **CGNAT não é problema**: quem abre a conexão é a loja (de dentro para fora),
  então não precisa abrir porta no roteador nem ter IP fixo.
- **O vídeo só trafega pela VPS quando alguém está assistindo de fora.** O
  túnel fica parado, só com um sinal de vida a cada 30 s. A gravação fica
  sempre no disco da loja.
- **Isolamento entre clientes**: cada loja só consegue publicar o próprio
  subdomínio. Uma loja nunca consegue "tomar" o endereço de outra.
- **Suspensão de assinatura**: basta marcar `"active": false` no cadastro. O
  acesso remoto é bloqueado na hora (sem reiniciar nada) e o túnel cai no
  próximo sinal de vida. A gravação local continua.

## Plano por etapas

| Etapa | Entrega | Status |
|---|---|---|
| **1. Ponte VPS + túnel** | VPS com Caddy (HTTPS automático), frps e o `gatekeeper` (valida cada loja e a assinatura). Loja com Frigate gravando 24h + túnel. Instalação por Docker. | **esta entrega** |
| **2. Agente da loja (Go)** | Um único programa para Windows, macOS e Linux que: descobre câmeras na rede (ONVIF), configura o Frigate, mantém o túnel (frp embutido) e publica o endereço local para o acesso direto. Atualização automática. | próxima |
| **3. App instalável** | Instalador com interface (Windows `.exe`, macOS `.dmg`, Linux) que instala Docker/Frigate e o agente, com assistente "encontrar câmeras". | depois |
| **4. Portal e cobrança** | Painel do administrador (cadastrar loja, gerar token, suspender), cobrança recorrente (ex.: Asaas ou Mercado Pago) que ativa e suspende sozinha, e app/PWA do cliente que escolhe acesso local ou remoto. | depois |

### Acesso direto dentro da loja (etapa 2)

Hoje (etapa 1) quem está na loja já pode abrir `http://IP-DO-SERVIDOR:8971`
direto, sem VPS. A etapa 2 deixa isso **automático**, com um único endereço:

1. O agente descobre o IP local do servidor (ex.: `192.168.1.50`) e avisa a VPS.
2. A VPS cria o nome `loja1-local.monitoramentocomodoro.codex.app.br` apontando para esse IP
   interno e emite um certificado HTTPS válido para ele (mesma técnica usada
   pelo Plex). Esse nome só funciona de dentro da loja.
3. O app do cliente (e a página `loja1.monitoramentocomodoro.codex.app.br`) testa primeiro o
   endereço local, com 1 segundo de limite. Respondeu: usa a rede interna, o
   vídeo nem sai da loja. Não respondeu: usa a VPS.

Resultado: o cliente usa sempre o mesmo app ou link, e o sistema escolhe o
caminho mais rápido. Assistir de dentro da loja não gasta banda da VPS.

### Sobre Windows e macOS

O Frigate roda em Docker, que funciona em Windows (Docker Desktop/WSL2),
macOS (Docker Desktop) e Linux. Para gravar 24h com várias câmeras, o mais
estável e barato é um **mini PC dedicado com Linux** (ex.: Intel N100), porque
usa a aceleração de vídeo do processador. No Mac o Docker não tem acesso à
GPU, então serve para poucas câmeras.

## Etapa 1: como instalar

### Na VPS

1. No DNS de `codex.app.br`, crie dois registros apontando para o IP da VPS:
   - `A  monitoramentocomodoro`  (endereço que as lojas usam para o túnel)
   - `A  *.monitoramentocomodoro`  (curinga: `loja1.monitoramentocomodoro.codex.app.br`, `loja2...`)
2. Libere as portas 80, 443 e 7000 no firewall.
3. Configure:

   ```bash
   cd remote-access/vps
   cp .env.example .env              # preencha DOMAIN, ACME_EMAIL e FRP_TOKEN
   cp data/clients.example.json data/clients.json
   docker compose up -d --build
   ```

### Cadastrar uma loja

```bash
docker compose run --rm gatekeeper new-token
```

Coloque o `token_sha256` em `data/clients.json` (com o `id` da loja, ex.
`loja1`) e entregue o `token` para a loja. O arquivo é relido sozinho, não
precisa reiniciar.

### Na loja

```bash
cd remote-access/client
cp .env.example .env                       # VPS_HOST, CLIENT_ID, FRP_TOKEN, CLIENT_TOKEN
cp config/config.example.yml config/config.yml   # ajuste as câmeras
docker compose up -d
```

- Na loja: `http://IP-DO-SERVIDOR:8971`
- De fora: `https://loja1.monitoramentocomodoro.codex.app.br`

Na primeira subida o Frigate mostra no log a senha do usuário `admin`
(`docker compose logs frigate`).

## Componentes

- `vps/`: Caddy + frps + gatekeeper (docker compose).
- `gatekeeper/`: serviço em Go, sem dependências externas. Implementa o plugin
  de servidor do frp (`Login`, `NewProxy`, `Ping`) e os endpoints do Caddy
  (`/caddy/ask` para emitir certificado só para lojas cadastradas e
  `/caddy/check` para bloquear assinaturas suspensas). Testes: `go test ./...`.
- `mac-teste/`: kit de teste para Mac (Apple Silicon) que grava na própria pasta, com
  script para achar câmeras ONVIF na rede.
- `client/`: Frigate + frpc (docker compose) e configuração base com gravação
  contínua.

Versões usadas: frp v0.72.0 e Caddy 2.11.

Limite do Let's Encrypt: cada loja ganha o próprio certificado, e o Let's
Encrypt emite até 50 certificados novos por semana para `codex.app.br`. Isso
basta para o começo. Acima de dezenas de lojas novas por semana, trocamos para
um certificado curinga (exige acesso à API do DNS).

## Observação sobre a marca

O código do Frigate é MIT e pode ser usado comercialmente, mas o nome e o
logo "Frigate" são marca registrada (veja `TRADEMARK.md`). O produto vendido
precisa ter nome e logo próprios: o nome escolhido é **Comodoro
Monitoramento**. Antes de investir em logo e domínio, vale registrar a marca
no INPI (classes 9, 42 e 45: software, serviço online e segurança).
