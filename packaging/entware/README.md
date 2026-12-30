# Entware IPK

IPK-пакеты и локальный feed собираются скриптом `scripts/build-release.sh` из
корня проекта:

```sh
GO=/path/to/go1.24+ scripts/build-release.sh
```

Артефакты:

```text
dist/netcraze-nvr_<version>-1_aarch64-3.10.ipk
dist/netcraze-nvr_<version>-1_armv7-3.2.ipk
dist/netcraze-nvr_<version>-1_mipsel-3.4.ipk
dist/feed/<repo-arch>/Packages
dist/feed/<repo-arch>/Packages.gz
dist/netcraze-nvr_<version>_linux_<suffix>.tar.gz
dist/SHA256SUMS
```

`repo-arch`: `aarch64-k3.10`, `armv7sf-k3.2`, `mipselsf-k3.4`.
`ipk-arch`: `aarch64-3.10`, `armv7-3.2`, `mipsel-3.4`.

Пакет:

- собран как gzip-tar с `debian-binary` (2.0), `data.tar.gz` и
  `control.tar.gz`, как это принято в Entware;
- зависит от `ffmpeg`, `ffprobe`, `go2rtc`;
- устанавливает бинарник, init-скрипт и уведомления в `/opt`;
- содержит `postinst`, запускающий службу, и `prerm`, останавливающий её;
- не содержит пользовательской конфигурации и не выбирает хранилище.

После установки через opkg настройте хранилище в веб-интерфейсе или выполните
`/opt/sbin/netcraze-nvr storage-init -config-dir /opt/etc/netcraze-nvr <путь>`.

Локальный feed можно раздать по HTTP (см. docs/INSTALL.md). Установщик не
изменяет `/opt/etc/opkg.conf`; добавление источника - ручное действие
администратора.

Публикация в официальный репозиторий Entware не выполнялась. Для публикации
потребуются собственный HTTP(S)-хостинг, подпись пакетов (в текущей версии
не реализована) и проверка на целевых архитектурах.
