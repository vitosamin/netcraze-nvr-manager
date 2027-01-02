# Установка с GitHub

Нужны роутер Netcraze с включённым Entware/OPKG, доступ root по SSH, интернет
на роутере, внешний накопитель и одноразовый ключ от владельца репозитория.
Установщик не меняет прошивку, сеть и firewall.

## Одна команда

На роутере в SSH под root:

```sh
curl -fsSL https://raw.githubusercontent.com/vitosamin/netcraze-nvr-manager/main/install-github.sh -o /tmp/install-nvr.sh
sh /tmp/install-nvr.sh --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX --storage /tmp/mnt/<uuid-накопителя>
```

Замените `<uuid-накопителя>` на реальную точку монтирования внешнего диска
(`ls /tmp/mnt/`). Если накопитель пока не выбран, уберите `--storage ...` и
выберите его позже в разделе "Хранилище".

Что делает скрипт: определяет архитектуру по `uname -m` и `/opt/etc/opkg.conf`,
скачивает архив последнего релиза с GitHub, сверяет SHA-256, распаковывает и
запускает `install.sh`. Установщик проверяет ключ через
`https://smartsystem39.ru/nvr-key/activate`, ставит пакеты Entware, службу и
автозапуск.

Ключ одноразовый: после проверки он помечается использованным, и повторная
установка с ним будет отклонена. Если `curl` на роутере нет, скачайте
`install-github.sh` с GitHub другим способом или установите `curl` через
`opkg install curl`.

## После установки

```sh
cat /opt/etc/netcraze-nvr/initial-admin-password
```

Откройте `http://<LAN-IP-роутера>:8088`, войдите как `admin` и смените
временный пароль.

## Ручной вариант

Если нужно скачать архив вручную, возьмите на странице
[Releases](https://github.com/vitosamin/netcraze-nvr-manager/releases/latest)
файл для своей архитектуры (`arm64` для Titan SE и Ultra, `armv7`, `mipsel`),
скопируйте его на роутер в `/tmp` и выполните:

```sh
mkdir -p /tmp/nvr-install && tar -xzf /tmp/netcraze-nvr_0.1.4_linux_arm64.tar.gz -C /tmp/nvr-install && cd /tmp/nvr-install && ./install.sh install --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX --storage /tmp/mnt/<uuid-накопителя>
```

Подробности, обновление, откат и удаление: [docs/INSTALL.md](docs/INSTALL.md).

## Обновление

Если приложение уже установлено, обновление не требует ключа:

```sh
curl -fsSL https://raw.githubusercontent.com/vitosamin/netcraze-nvr-manager/main/install-github.sh -o /tmp/install-nvr.sh
sh /tmp/install-nvr.sh --update
```
