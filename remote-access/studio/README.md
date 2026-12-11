# Comodoro Studio

App de computador do Comodoro Monitoramento. Roda no Mac, no Windows e no Linux
(mesmo código, em Go, sem dependências nativas).

O que ele faz:

- Escolhe a pasta onde as gravações ficam (pode ser um HD externo).
- Liga e desliga o gravador (Frigate no Docker/OrbStack) e mostra a senha inicial.
- **Procura câmeras na rede** (ONVIF). Com o usuário e a senha da câmera, descobre
  sozinho os endereços de vídeo (principal para gravar, secundário para detectar)
  e adiciona a câmera ao gravador.
- Ativa o acesso de fora da loja (túnel para `monitoramento.codex.app.br/<loja>`).

A interface abre no navegador, em `http://127.0.0.1:47800`, e só aceita conexões
do próprio computador. Fechar o Studio não para a gravação.

## Compilar

```bash
./build.sh 0.1.0
```

Gera em `dist/`:

- `ComodoroStudio-<versão>-mac-arm64.zip` (Apple Silicon) e `-mac-amd64.zip` (Intel)
- `ComodoroStudio-<versão>-windows.exe`
- `comodoro-studio-<versão>-linux-amd64`

O app do Mac ainda não é assinado com certificado da Apple. Na primeira vez, abra
com botão direito > Abrir. Para distribuir para clientes, o próximo passo é
assinar e notarizar (conta Apple Developer).

## Testes

```bash
go test ./...
```

Cobrem o cliente ONVIF (assinatura WS-Security, relógio da câmera diferente,
senha errada, câmeras que informam IP errado), a edição do `config.yml` e a
proteção da API local.
