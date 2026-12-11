# Comodoro Monitoramento: teste no Mac

Grava as câmeras 24h no HD **extra2** (pasta `gravacoes/`, ao lado deste arquivo).

## 1. Instalar o Docker (uma vez)

Instale o [OrbStack](https://orbstack.dev) (mais leve, recomendado) ou o
[Docker Desktop](https://docs.docker.com/desktop/setup/install/mac-install/).
O HD externo precisa estar conectado sempre que o Frigate estiver rodando.

## 2. Subir

No Terminal:

```bash
cd /Volumes/extra2/Projetos/cameras/comodoro-teste
docker compose up -d
docker logs comodoro-frigate 2>&1 | grep -i -A2 password
```

O último comando mostra a senha do usuário `admin` (só aparece na primeira vez).

## 3. Abrir o painel

- No próprio Mac: http://localhost:8971
- Em outro aparelho da mesma rede: http://IP-DO-MAC:8971
  (o IP aparece em Ajustes do Sistema > Rede)

## 4. Adicionar as câmeras

Para achar as câmeras da rede:

```bash
python3 descobrir-cameras.py
```

Depois, no painel, use o assistente de adicionar câmera com o IP, o usuário e a
senha de cada câmera. Também dá para editar `config/config.yml` direto.

## 5. Acesso de fora (quando a VPS estiver pronta)

Gravações e ao vivo ficam disponíveis pela VPS do mesmo jeito que na rede local.

```bash
cp .env.example .env      # preencha VPS_HOST, CLIENT_ID, FRP_TOKEN e CLIENT_TOKEN
docker compose --profile remoto up -d
```

## Parar

```bash
docker compose down
```

As gravações continuam na pasta `gravacoes/`.
