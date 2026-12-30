# Установка за 2 шага

Нужны роутер Netcraze с включённым Entware/OPKG, доступ root по SSH и
внешний накопитель. Установщик не меняет прошивку, сеть и firewall.

## Шаг 1. Скачать архив

Откройте [Releases](https://github.com/vitosamin/netcraze-nvr-manager/releases/latest)
и скачайте файл для архитектуры роутера:

| Архитектура | Файл |
|---|---|
| AArch64 (NC-4210 Titan SE, NC-1812 Ultra) | [netcraze-nvr_0.1.0_linux_arm64.tar.gz](https://github.com/vitosamin/netcraze-nvr-manager/releases/download/v0.1.0/netcraze-nvr_0.1.0_linux_arm64.tar.gz) |
| ARMv7 | [netcraze-nvr_0.1.0_linux_armv7.tar.gz](https://github.com/vitosamin/netcraze-nvr-manager/releases/download/v0.1.0/netcraze-nvr_0.1.0_linux_armv7.tar.gz) |
| MIPSel | [netcraze-nvr_0.1.0_linux_mipsel.tar.gz](https://github.com/vitosamin/netcraze-nvr-manager/releases/download/v0.1.0/netcraze-nvr_0.1.0_linux_mipsel.tar.gz) |

Если не уверены в архитектуре, выполните на роутере `uname -m` и посмотрите
`/opt/etc/opkg.conf`. Архив нужно скопировать на роутер, например в `/tmp`.
Репозиторий приватный: для скачивания нужен вход в GitHub с доступом.

## Шаг 2. Одна команда на роутере

Пример для ARM64. Замените имя архива на своё и путь накопителя на реальную
точку монтирования внешнего диска:

```sh
mkdir -p /tmp/nvr-install && tar -xzf /tmp/netcraze-nvr_0.1.0_linux_arm64.tar.gz -C /tmp/nvr-install && cd /tmp/nvr-install && ./install.sh install --storage /tmp/mnt/<uuid-накопителя>
```

Если накопитель пока не выбран, уберите `--storage ...` и выберите его позже
в разделе "Хранилище".

Установщик проверит архитектуру, RAM и место, при необходимости поставит
`ffmpeg`, `ffprobe`, `go2rtc` через `opkg`, установит службу и автозапуск.
Для `opkg` нужен интернет на роутере, либо заранее установленные пакеты и
флаг `--no-deps`.

## После установки

```sh
cat /opt/etc/netcraze-nvr/initial-admin-password
```

Откройте `http://<LAN-IP-роутера>:8088`, войдите как `admin` и смените
временный пароль. Для удалённого доступа используйте только VPN.

Подробности, IPK, обновление, откат и удаление: [docs/INSTALL.md](docs/INSTALL.md).
