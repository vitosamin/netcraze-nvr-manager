# Установка и обслуживание

## Подготовка роутера

1. Убедитесь, что в Netcraze включён компонент OPKG/Entware. Установщик не
   устанавливает сам Entware и не меняет прошивку.
2. Подключите внешний накопитель и смонтируйте его штатными средствами
   роутера. Никогда не используйте `/storage`, корень, `/overlay` или `/tmp`
   как архив: приложение отклонит такой путь.
3. Проверьте архитектуру:

   ```sh
   uname -m
   cat /opt/etc/opkg.conf | grep -E 'aarch64|armv7|mipsel'
   ```

   Для AArch64 нужен релиз `arm64`, для ARMv7 - `armv7`, для MIPSel -
   `mipsel`. Не подставляйте бинарник другой архитектуры.
4. Убедитесь, что на `/opt` достаточно места. Бинарник занимает около
   12 МБ, предыдущая версия при обновлении - ещё столько же; ffmpeg, ffprobe
   и go2rtc из Entware требуют дополнительного места.
5. Получите одноразовый ключ установки у владельца репозитория. Для установки
   нужен интернет: GitHub, сервер ключей и репозитории `opkg`.

## Установка одной командой с GitHub

На роутере по SSH под root:

```sh
curl -fsSL https://raw.githubusercontent.com/vitosamin/netcraze-nvr-manager/main/install-github.sh -o /tmp/install-nvr.sh
sh /tmp/install-nvr.sh --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX --storage /tmp/mnt/<uuid-накопителя>
```

`install-github.sh` определяет архитектуру по `uname -m` и `/opt/etc/opkg.conf`,
скачивает `SHA256SUMS` и архив последнего релиза с GitHub, сверяет SHA-256,
распаковывает архив и запускает `install.sh install`. Параметр `--storage`
необязателен. Для конкретной версии добавьте `--version 0.1.3`, для ручного
выбора архитектуры - `--arch arm64` (или `armv7`, `mipsel`). Опции `--no-deps`,
`--no-start` и `--skip-arch-check` передаются установщику. При разовом сбое
сети или DNS загрузка `SHA256SUMS` и архива повторяется до трёх раз.

## Установка из архива вручную

Релиз скачивается со страницы
[Releases](https://github.com/vitosamin/netcraze-nvr-manager/releases/latest)
или собирается локально в `dist/`:

```text
netcraze-nvr_0.1.3_linux_arm64.tar.gz
netcraze-nvr_0.1.3_linux_armv7.tar.gz
netcraze-nvr_0.1.3_linux_mipsel.tar.gz
netcraze-nvr_0.1.3_linux_amd64.tar.gz  (для стенда/разработки)
```

Внутри архива: `install.sh`, `install-github.sh`, `S99netcraze-nvr.in`,
`bin/netcraze-nvr`, `ARCH`, `VERSION`, лицензии и документация.

```sh
mkdir -p /tmp/nvr-install
cd /tmp/nvr-install
tar -xzf /tmp/netcraze-nvr_0.1.3_linux_arm64.tar.gz
./install.sh install --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX --storage /tmp/mnt/<uuid-накопителя>
```

Что делает установщик:

- проверяет архитектуру по `ARCH` и `opkg.conf`/`uname`;
- проверяет RAM и свободное место в `/opt`;
- при необходимости вызывает `opkg update` и
  `opkg install ffmpeg ffprobe go2rtc curl`;
- отправляет `--key` на сервер активации и требует ответ `ok: true`;
  без ключа или с использованным ключом установка завершается ошибкой;
- копирует бинарник в `/opt/sbin/netcraze-nvr`;
- устанавливает `/opt/etc/init.d/S99netcraze-nvr`, который запускается
  `rc.unslung` при загрузке Entware;
- создаёт каталоги `/opt/etc/netcraze-nvr` и `/opt/var/netcraze-nvr` с
  правами 0700;
- с `--storage` создаёт маркер `.netcraze-nvr-storage`, проверяет внешний
  накопитель и сохраняет путь в `config.json`;
- запускает службу и проверяет, что процесс жив.

Без `--storage` служба запускается, но запись не идёт до настройки хранилища
в веб-интерфейсе.

Опции:

- `--key KEY` - одноразовый ключ установки (обязателен для `install`).
- `--binary PATH` - использовать указанный бинарник.
- `--no-deps` - не вызывать opkg (зависимости и `curl` уже установлены).
- `--no-start` - только разложить файлы.
- `--skip-arch-check` - только для стенда/разработки.

## Ключ установки

Ключ выдаёт владелец репозитория. Формат: `NVR-XXXX-XXXX-XXXX-XXXX-XXXX`.
Ключ одноразовый. Установщик отправляет его на
`https://smartsystem39.ru/nvr-key/activate`, сервер помечает ключ
использованным и отклоняет повтор. Команды `update`, `rollback`, `uninstall` и
`status` ключ не требуют.

Проверка ключа выполняется после установки зависимостей и до замены файлов
приложения. Если установка сорвётся позже (например, хранилище не прошло
проверку или служба не запустилась), ключ уже будет списан; владелец может
вернуть его вручную на сервере.

Репозиторий публичный: исходники и архивы доступны всем. Проверка ключа в
установщике рассчитана на обычный сценарий; подготовленный пользователь может
собрать проект из исходников или обойти проверку. Для строгого ограничения
нужен закрытый репозиторий с бинарниками или лицензирование в самом приложении.

## Первый вход

```sh
cat /opt/etc/netcraze-nvr/initial-admin-password
```

Веб-интерфейс: `http://<LAN-IP>:8088`. Пароль одноразовый, при первом входе
интерфейс потребует заменить его. После смены файл удаляется.

Служба по умолчанию слушает `0.0.0.0:8088`, то есть локальную сеть. Наружу
порт публиковать не нужно. Если штатный firewall роутера выключен, включите
его средствами роутера; установщик firewall не меняет.

Если пароль утерян:

```sh
/opt/etc/init.d/S99netcraze-nvr stop
/opt/sbin/netcraze-nvr reset-admin -config-dir /opt/etc/netcraze-nvr
/opt/etc/init.d/S99netcraze-nvr start
cat /opt/etc/netcraze-nvr/initial-admin-password
```

`reset-admin` создаёт новый одноразовый пароль. Чтобы старые сессии не
оставались активными, служба останавливается перед сбросом; сессии хранятся
в памяти и после рестарта исчезают.

## Хранилище

Хранилище можно задать установщиком или в разделе "Хранилище". В списке
показываются только подходящие смонтированные файловые системы. При
сохранении:

- корень должен быть абсолютным;
- файл-маркер `.netcraze-nvr-storage` должен находиться в корне;
- системные точки монтирования и tmpfs отклоняются;
- в конфигурации сохраняются свободный резерв и лимит архива.

При пропадании накопителя запись останавливается и возобновляется после его
возвращения. Приложение не переключается на внутреннюю память.

Сетевые хранилища (NFS/CIFS) должны быть смонтированы средствами роутера.
Ответственность за монтирование, права и сетевую доступность несёт
администратор.

## Обновление

Если установка была сделана через `install-github.sh`, обновление не требует
ключа и делается одной командой:

```sh
curl -fsSL https://raw.githubusercontent.com/vitosamin/netcraze-nvr-manager/main/install-github.sh -o /tmp/install-nvr.sh
sh /tmp/install-nvr.sh --update
```

Ручной вариант из распакованного архива:

```sh
mkdir -p /tmp/nvr-update && cd /tmp/nvr-update
tar -xzf /tmp/netcraze-nvr_0.1.3_linux_arm64.tar.gz
./install.sh update
```

Обновление:

- сохраняет `/opt/sbin/netcraze-nvr.prev`;
- заменяет бинарник и init-скрипт;
- не трогает `config.json`, `cameras.enc`, `users.json`, `master.key`,
  журналы, события и внешний архив;
- перезапускает службу.

Если новая версия не запустилась, установщик пытается вернуть предыдущий
бинарник. Ручной откат:

```sh
./install.sh rollback
```

Повторный `rollback` меняет версии обратно, потому что предыдущая версия
остаётся в `.prev`.

Перед обновлением рекомендуется скачать резервную копию конфигурации в
веб-интерфейсе.

## IPK и локальный feed Entware (локальная сборка)

IPK и feed собираются скриптом `scripts/build-release.sh` в `dist/`, но не
загружаются в публичный релиз: `opkg install` ставит пакет мимо проверки
одноразового ключа. Ключ проверяется установщиком `install.sh`, поэтому
обычный путь установки - архив релиза или `install-github.sh`.

В `dist/` собираются:

```text
netcraze-nvr_0.1.3-1_aarch64-3.10.ipk
netcraze-nvr_0.1.3-1_armv7-3.2.ipk
netcraze-nvr_0.1.3-1_mipsel-3.4.ipk
feed/aarch64-k3.10/Packages
feed/aarch64-k3.10/Packages.gz
feed/armv7sf-k3.2/...
feed/mipselsf-k3.4/...
```

Установка:

```sh
opkg install ./netcraze-nvr_0.1.3-1_aarch64-3.10.ipk
```

Пакет зависит от `ffmpeg`, `ffprobe`, `go2rtc`. IPK не содержит
пользовательскую конфигурацию и не выбирает накопитель: после установки
войдите в интерфейс и настройте хранилище (или выполните
`netcraze-nvr storage-init`). Автозапуск обеспечивает
`/opt/etc/init.d/S99netcraze-nvr`.

Локальный feed можно раздавать по HTTP с компьютера в локальной сети:

```sh
cd dist/feed/aarch64-k3.10
python3 -m http.server 8080
```

На роутере можно добавить источник в `/opt/etc/opkg.conf` (по согласованию с
владельцем роутера, установщик этого не делает):

```text
src/gz netcraze-nvr http://<ip-компьютера>:8080
```

Затем `opkg update` и `opkg install netcraze-nvr`. Публичный Entware-репозиторий
проекта не создавался; IPK и локальный feed являются артефактами сборки.

## Удаление

```sh
./install.sh uninstall
```

Удаляются бинарник, `.prev`, init-скрипт, `/opt/share/netcraze-nvr` и
`/tmp/netcraze-nvr`. Конфигурация, журналы и архив остаются.

```sh
./install.sh uninstall --purge
```

Дополнительно удаляются `/opt/etc/netcraze-nvr` и `/opt/var/netcraze-nvr`.

```sh
./install.sh uninstall --purge --purge-archive
```

Дополнительно удаляются `<storage.root>/archive`, `<storage.root>/exports` и
маркер хранилища. Удаление архива выполняется только если корень задан в
конфигурации, является абсолютным, не равен `/` и в нём есть маркер
`.netcraze-nvr-storage`. Это явная destructive-операция.

После удаления, выполненного вручную, проверьте, что в
`/opt/etc/init.d/rc.unslung` не осталось ссылок на S99netcraze-nvr: установщик
использует `/opt/etc/init.d/rc.unslung`, который сам обходит каталог
`/opt/etc/init.d`, поэтому отдельных правок rc.unslung не требуется.

## Диагностика

```sh
/opt/etc/init.d/S99netcraze-nvr status
tail -n 100 /opt/var/netcraze-nvr/console.log
tail -n 100 /opt/var/netcraze-nvr/app.log
curl -fsS http://127.0.0.1:8088/healthz
```

Журнал приложения также доступен в разделе "Журнал". Файл app.log ограничен
2 МиБ и ротируется; old-файл хранится как app.log.1.
