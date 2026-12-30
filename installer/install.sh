#!/bin/sh
#
# Netcraze NVR Manager installer for Netcraze / Keenetic devices with Entware.
# Writes only into the Entware tree (/opt by default). It does not change the
# firmware, network configuration, firewall rules or existing services.
#
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PREFIX=${NVR_PREFIX:-/opt}
PATH="$PREFIX/sbin:$PREFIX/bin:$PATH"
export PATH
NAME=netcraze-nvr
BIN="$PREFIX/sbin/netcraze-nvr"
INIT="$PREFIX/etc/init.d/S99netcraze-nvr"
CONFIG_DIR="$PREFIX/etc/netcraze-nvr"
STATE_DIR="$PREFIX/var/netcraze-nvr"
SHARE_DIR="$PREFIX/share/netcraze-nvr"
RUNTIME_DIR="/tmp/netcraze-nvr"
ACTION=${1:-install}
if [ "$#" -gt 0 ]; then
  shift
fi

ACTIVATION_URL=${NVR_ACTIVATION_URL:-https://smartsystem39.ru/nvr-key/activate}
KEY=""

PROG=$0
die() { echo "ОШИБКА: $*" >&2; exit 1; }
say() { echo "==> $*"; }
have() { command -v "$1" >/dev/null 2>&1; }

usage() {
  cat <<EOF
Netcraze NVR Manager installer

Использование:
  $0 install --key KEY [--binary PATH] [--storage PATH] [--no-deps] [--no-start]
  $0 update [--binary PATH] [--no-deps] [--no-start]
  $0 rollback
  $0 uninstall [--purge] [--purge-archive]
  $0 status

Команды:
  install   установить приложение, зависимости Entware, службу и автозапуск
  update    заменить бинарник, сохранив настройки, ключи, пользователей и архив
  rollback  вернуть предыдущий бинарник (.prev) и перезапустить службу
  uninstall удалить приложение и init-скрипт; настройки и архив сохраняются
  status    показать версию, состояние службы и путь хранилища

Опции:
  --key KEY      одноразовый ключ установки (обязателен для install)
  --binary PATH  взять бинарник из указанного места (иначе ./bin/netcraze-nvr)
  --storage PATH инициализировать внешний накопитель и прописать его в конфигурацию
  --no-deps      не устанавливать ffmpeg, ffprobe, go2rtc и curl через opkg
  --no-start     не запускать службу после установки или обновления
  --purge        при удалении также удалить каталоги конфигурации и состояния
  --purge-archive при удалении удалить archive/exports и маркер на внешнем накопителе
  --skip-arch-check  пропустить проверку архитектуры (только для стенда)

Установщик не меняет прошивку, сеть, firewall и другие службы роутера.
EOF
}

require_value() {
  [ "$#" -ge 2 ] || die "для $1 нужно значение"
}

# Parse common options. Sets BINARY, STORAGE, KEY, NO_DEPS, NO_START, PURGE,
# PURGE_ARCHIVE, SKIP_ARCH.
BINARY=""
STORAGE=""
NO_DEPS=0
NO_START=0
PURGE=0
PURGE_ARCHIVE=0
SKIP_ARCH=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --key)
      require_value "$@"; KEY=$2; shift 2 ;;
    --binary)
      require_value "$@"; BINARY=$2; shift 2 ;;
    --storage)
      require_value "$@"; STORAGE=$2; shift 2 ;;
    --no-deps) NO_DEPS=1; shift ;;
    --no-start) NO_START=1; shift ;;
    --purge) PURGE=1; shift ;;
    --purge-archive) PURGE_ARCHIVE=1; shift ;;
    --skip-arch-check) SKIP_ARCH=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "неизвестный параметр: $1" ;;
  esac
done

detect_arch() {
  if [ -r "$PREFIX/etc/opkg.conf" ]; then
    for a in aarch64-k3.10 armv7sf-k3.2 mipselsf-k3.4; do
      if grep -q "$a" "$PREFIX/etc/opkg.conf" 2>/dev/null; then
        echo "$a"
        return 0
      fi
    done
  fi
  case "$(uname -m 2>/dev/null || echo unknown)" in
    aarch64|arm64) echo "aarch64-k3.10" ;;
    armv7l|armv7) echo "armv7sf-k3.2" ;;
    mips*) echo "mipselsf-k3.4" ;;
    x86_64|amd64) echo "x86_64" ;;
    *) echo "unknown" ;;
  esac
}

check_arch() {
  [ "$SKIP_ARCH" = "1" ] && return 0
  if [ -f "$SCRIPT_DIR/ARCH" ]; then
    want=$(cat "$SCRIPT_DIR/ARCH" 2>/dev/null || true)
    got=$(detect_arch)
    if [ -n "$want" ] && [ "$want" != "$got" ]; then
      die "пакет собран для $want, а устройство/Entware использует $got. Скачайте релиз для своей архитектуры."
    fi
    if [ -z "$want" ]; then
      echo "ВНИМАНИЕ: файл ARCH пуст, проверка архитектуры пропущена."
    fi
  else
    echo "ВНИМАНИЕ: рядом с install.sh нет файла ARCH, проверка архитектуры пропущена."
  fi
}

check_platform() {
  [ -d "$PREFIX" ] || die "каталог $PREFIX не найден. Включите компонент OPKG/Entware в интерфейсе Netcraze, затем повторите установку."
  if [ "$PREFIX" != "/opt" ] && [ "$(id -u)" != "0" ]; then
    echo "ВНИМАНИЕ: установка в тестовый префикс $PREFIX без root."
  fi
  if [ "$PREFIX" = "/opt" ] && [ "$(id -u)" != "0" ]; then
    die "установка в /opt требует прав root. Запустите через SSH под root."
  fi
  if [ "$NO_DEPS" != "1" ]; then
    if ! have opkg && [ ! -x "$PREFIX/bin/opkg" ]; then
      die "opkg не найден. Установите компонент OPKG/Entware в интерфейсе Netcraze или используйте --no-deps, если нужные пакеты уже установлены."
    fi
  fi
  mem_kb=$(awk '/^MemTotal:/ {print $2; exit}' /proc/meminfo 2>/dev/null || echo 0)
  if [ "${mem_kb:-0}" -lt 180000 ] 2>/dev/null; then
    die "слишком мало RAM: ${mem_kb} КБ. Минимум для NVR Manager: около 180 МиБ."
  fi
  if [ "${mem_kb:-0}" -lt 450000 ] 2>/dev/null; then
    echo "ВНИМАНИЕ: ${mem_kb} КБ RAM. Рекомендуется 512 МиБ и больше; число камер будет ограничено."
  fi
  free_kb=$(df -kP "$PREFIX" 2>/dev/null | awk 'NR==2 {print $4}' || true)
  if [ -n "${free_kb:-}" ] && [ "$free_kb" -lt 30000 ] 2>/dev/null; then
    die "на $PREFIX свободно менее 30 МиБ. Освободите место."
  fi
  if [ -n "${free_kb:-}" ] && [ "$free_kb" -lt 120000 ] 2>/dev/null; then
    echo "ВНИМАНИЕ: на $PREFIX свободно менее 120 МиБ; для go2rtc и ffmpeg может понадобиться больше места."
  fi
}

activate_key() {
  [ -n "$KEY" ] || die "для установки нужен одноразовый ключ: добавьте --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX. Ключ выдаёт владелец релиза."
  clean_key=$(printf '%s' "$KEY" | LC_ALL=C tr -cd 'A-Za-z0-9-')
  [ -n "$clean_key" ] || die "пустой ключ установки"
  say "Проверяю одноразовый ключ"
  payload=$(printf '{"key":"%s"}' "$clean_key")
  body="${TMPDIR:-/tmp}/nvr-key.$$.body"
  hdr="${TMPDIR:-/tmp}/nvr-key.$$.hdr"
  : > "$body" || die "не удалось создать временный файл в ${TMPDIR:-/tmp}"
  : > "$hdr" || { rm -f "$body"; die "не удалось создать временный файл в ${TMPDIR:-/tmp}"; }
  code=000
  if have curl; then
    code=$(curl -sS --connect-timeout 10 --max-time 25 -o "$body" -w '%{http_code}' \
      -H 'Content-Type: application/json' -d "$payload" "$ACTIVATION_URL" 2>/dev/null) || code=000
  elif have wget && wget --help 2>&1 | grep -q -- '--post-data'; then
    wget -q -S --header='Content-Type: application/json' --post-data="$payload" \
      -O "$body" "$ACTIVATION_URL" 2>"$hdr" || true
    code=$(grep -o 'HTTP/[0-9.]* [0-9][0-9][0-9]' "$hdr" 2>/dev/null | tail -n 1 | awk '{print $2}' || true)
    [ -n "$code" ] || code=000
  else
    rm -f "$body" "$hdr"
    die "для проверки ключа нужен curl (или GNU wget). Установите curl через opkg и повторите."
  fi
  ok=0
  if grep -q '"ok":true' "$body" 2>/dev/null; then ok=1; fi
  rm -f "$body" "$hdr"
  case "$code" in
    200)
      [ "$ok" = "1" ] || die "сервер ключей вернул неожиданный ответ"
      say "Ключ принят, он отмечен использованным"
      ;;
    404) die "ключ не найден. Проверьте, что скопировали его целиком." ;;
    409) die "этот ключ уже использован. Нужен новый одноразовый ключ." ;;
    429) die "слишком много попыток. Повторите через минуту." ;;
    000) die "не удалось связаться с сервером ключей: $ACTIVATION_URL" ;;
    *) die "сервер ключей отклонил установку (HTTP $code)." ;;
  esac
}

resolve_binary() {
  if [ -n "$BINARY" ]; then
    [ -f "$BINARY" ] || die "бинарник не найден: $BINARY"
    RESOLVED_BIN=$BINARY
  elif [ -f "$SCRIPT_DIR/bin/netcraze-nvr" ]; then
    RESOLVED_BIN="$SCRIPT_DIR/bin/netcraze-nvr"
  elif [ -f "$SCRIPT_DIR/../.build/netcraze-nvr" ]; then
    RESOLVED_BIN="$SCRIPT_DIR/../.build/netcraze-nvr"
  else
    die "бинарник не найден. Запускайте install.sh из распакованного релиза или укажите --binary PATH."
  fi
  [ -x "$RESOLVED_BIN" ] || chmod 755 "$RESOLVED_BIN" 2>/dev/null || true
  [ -x "$RESOLVED_BIN" ] || die "бинарник $RESOLVED_BIN не исполняемый"
}

init_ctl() {
  if [ -x "$INIT" ]; then
    "$INIT" "$1"
  else
    return 1
  fi
}

install_deps() {
  [ "$NO_DEPS" = "1" ] && { say "Зависимости не проверяются (--no-deps)"; return 0; }
  missing=""
  for c in ffmpeg ffprobe go2rtc curl; do
    if [ "$c" = "go2rtc" ]; then
      pkg="$PREFIX/bin/go2rtc"
    else
      pkg="$PREFIX/bin/$c"
    fi
    if ! have "$c" && [ ! -x "$pkg" ]; then
      missing="$missing $c"
    fi
  done
  if [ -z "$missing" ]; then
    say "ffmpeg, ffprobe, go2rtc и curl уже установлены"
    return 0
  fi
  say "Устанавливаю зависимости Entware:$missing"
  OPKG="$PREFIX/bin/opkg"
  [ -x "$OPKG" ] || OPKG=opkg
  "$OPKG" update >/dev/null 2>&1 || echo "ВНИМАНИЕ: opkg update не выполнен; пробую установку из текущих списков."
  if ! "$OPKG" install ffmpeg ffprobe go2rtc curl; then
    die "не удалось установить зависимости. Без интернета установите пакеты ffmpeg, ffprobe, go2rtc и curl вручную через opkg, затем повторите с --no-deps."
  fi
}

install_init() {
  [ -f "$SCRIPT_DIR/S99netcraze-nvr.in" ] || die "нет шаблона S99netcraze-nvr.in рядом с install.sh"
  tmp="$INIT.tmp.$$"
  sed "s|@PREFIX@|$PREFIX|g" "$SCRIPT_DIR/S99netcraze-nvr.in" > "$tmp"
  chmod 755 "$tmp"
  mv "$tmp" "$INIT"
}

backup_previous() {
  if [ -f "$BIN" ]; then
    cp -p "$BIN" "$BIN.prev.tmp.$$" || return 1
    mv "$BIN.prev.tmp.$$" "$BIN.prev" || return 1
    WAS_INSTALLED=1
  else
    WAS_INSTALLED=0
  fi
}

install_files() {
  say "Останавливаю службу перед заменой файлов"
  init_ctl stop >/dev/null 2>&1 || true
  mkdir -p "$PREFIX/sbin" "$PREFIX/etc/init.d" "$PREFIX/var" "$PREFIX/share" "$CONFIG_DIR" "$STATE_DIR" || die "не удалось создать каталоги в $PREFIX"
  chmod 700 "$CONFIG_DIR" "$STATE_DIR" 2>/dev/null || true
  backup_previous || die "не удалось сохранить предыдущий бинарник"
  tmp="$BIN.tmp.$$"
  cp "$RESOLVED_BIN" "$tmp" || die "не удалось скопировать бинарник"
  chmod 755 "$tmp"
  mv "$tmp" "$BIN" || die "не удалось установить бинарник"
  install_init || die "не удалось установить init-скрипт"
  mkdir -p "$SHARE_DIR"
  version=$(cat "$SCRIPT_DIR/VERSION" 2>/dev/null || true)
  if [ -z "$version" ]; then
    version=$("$BIN" version 2>/dev/null | awk '{print $2}' || true)
  fi
  [ -n "$version" ] || version="unknown"
  printf '%s\n' "$version" > "$SHARE_DIR/VERSION"
  if [ -f "$SCRIPT_DIR/LICENSE" ]; then cp "$SCRIPT_DIR/LICENSE" "$SHARE_DIR/LICENSE"; fi
  if [ -f "$SCRIPT_DIR/THIRD_PARTY_NOTICES.md" ]; then cp "$SCRIPT_DIR/THIRD_PARTY_NOTICES.md" "$SHARE_DIR/THIRD_PARTY_NOTICES.md"; fi
  say "Установлен Netcraze NVR Manager $version"
}

rollback_swap() {
  [ -f "$BIN.prev" ] || return 1
  [ -f "$BIN" ] || return 1
  tmp="$BIN.swap.$$"
  mv "$BIN" "$tmp" || return 1
  if ! mv "$BIN.prev" "$BIN"; then
    mv "$tmp" "$BIN" || true
    return 1
  fi
  mv "$tmp" "$BIN.prev"
  chmod 755 "$BIN"
  return 0
}

automatic_rollback() {
  echo "Новая версия не запустилась. Выполняю автоматический откат..." >&2
  init_ctl stop >/dev/null 2>&1 || true
  if rollback_swap; then
    if init_ctl start >/dev/null 2>&1 && init_ctl status >/dev/null 2>&1; then
      echo "Откат выполнен: работает предыдущая версия." >&2
      return 0
    fi
  fi
  echo "Автоматический откат не удался. Проверьте журнал $STATE_DIR/console.log" >&2
  return 1
}

start_and_check() {
  if [ "$NO_START" = "1" ]; then
    say "Служба не запускалась (--no-start)"
    return 0
  fi
  say "Запускаю службу"
  sleep 0.5
  if init_ctl start; then
    sleep 1
    if init_ctl status >/dev/null 2>&1; then
      say "Служба запущена"
      if [ -f "$CONFIG_DIR/initial-admin-password" ] && [ "$(id -u)" = "0" ]; then
        echo "Первый пароль администратора: $CONFIG_DIR/initial-admin-password (только root)."
      fi
      return 0
    fi
  fi
  return 1
}

cmd_install_or_update() {
  is_update=$1
  resolve_binary
  check_arch
  check_platform
  install_deps
  if [ "$is_update" = "0" ]; then
    activate_key
  fi
  if [ "$is_update" = "1" ]; then
    [ -f "$BIN" ] || die "обновление невозможно: приложение не установлено в $BIN. Используйте install."
  fi
  install_files
  if [ -n "$STORAGE" ]; then
    say "Инициализирую внешнее хранилище: $STORAGE"
    "$BIN" storage-init -config-dir "$CONFIG_DIR" "$STORAGE" || {
      echo "ОШИБКА: хранилище не прошло проверку. Служба не запущена." >&2
      exit 1
    }
  fi
  if ! start_and_check; then
    if [ "$is_update" = "1" ] && [ "$WAS_INSTALLED" = "1" ]; then
      automatic_rollback || true
    fi
    die "служба не запустилась. Смотрите $STATE_DIR/console.log и $STATE_DIR/app.log"
  fi
  if [ "$is_update" = "1" ]; then
    say "Обновление завершено. Настройки, пользователи, ключи и архив сохранены."
  else
    say "Установка завершена."
    echo "Откройте http://<LAN-IP-роутера>:8088 (порт из $CONFIG_DIR/config.json). Для внешнего доступа используйте только VPN."
    [ -n "$STORAGE" ] || echo "Хранилище не задано: откройте раздел Хранилище в веб-интерфейсе и выберите внешний накопитель до включения записи."
  fi
  say "Обновление/откат: $PROG update --binary <новый бинарник> ; $PROG rollback"
  say "Удаление: $PROG uninstall"
}

cmd_rollback() {
  [ -f "$BIN.prev" ] || die "предыдущая версия не найдена: $BIN.prev"
  say "Останавливаю службу для отката"
  init_ctl stop >/dev/null 2>&1 || true
  rollback_swap || die "не удалось поменять бинарники"
  chmod 755 "$BIN"
  say "Бинарники переключены. Предыдущая версия сохранена в $BIN.prev для повторного отката."
  if ! start_and_check; then
    die "служба не запустилась после отката. Проверьте $STATE_DIR/console.log"
  fi
  say "Откат завершён."
}

safe_remove_share() {
  case "$SHARE_DIR" in
    "$PREFIX"/*) rm -rf "$SHARE_DIR" ;;
    *) die "отказ: путь $SHARE_DIR вне $PREFIX" ;;
  esac
}

cmd_uninstall() {
  archive_root=""
  if [ "$PURGE_ARCHIVE" = "1" ] && [ -x "$BIN" ]; then
    archive_root=$("$BIN" storage-root -config-dir "$CONFIG_DIR" 2>/dev/null || true)
  fi
  say "Останавливаю и удаляю службу и бинарники"
  init_ctl stop >/dev/null 2>&1 || true
  rm -f "$INIT" "$INIT.tmp."* "$BIN" "$BIN.prev" "$BIN.prev.tmp."* "$BIN.swap."* "$BIN.tmp."*
  safe_remove_share
  rm -rf "$RUNTIME_DIR"
  if [ "$PURGE" = "1" ]; then
    say "Удаляю конфигурацию и состояние ($CONFIG_DIR, $STATE_DIR)"
    rm -rf "$CONFIG_DIR" "$STATE_DIR"
  fi
  if [ "$PURGE_ARCHIVE" = "1" ]; then
    case "$archive_root" in
      ""|"/") echo "ВНИМАНИЕ: корень архива не задан; записи не удалялись." ;;
      /*)
        if [ -f "$archive_root/.netcraze-nvr-storage" ]; then
          say "Удаляю архив и маркер в $archive_root"
          rm -rf "$archive_root/archive" "$archive_root/exports" "$archive_root/.netcraze-nvr-storage"
        else
          echo "ВНИМАНИЕ: маркер в $archive_root не найден; архив не удалялся."
        fi
        ;;
      *) echo "ВНИМАНИЕ: некорректный корень архива; архив не удалялся." ;;
    esac
  fi
  say "Приложение удалено."
  [ "$PURGE" = "1" ] || echo "Конфигурация и состояние сохранены: $CONFIG_DIR, $STATE_DIR"
  if [ "$PURGE_ARCHIVE" != "1" ]; then
    [ -n "$archive_root" ] || archive_root="<внешний накопитель>/archive"
    echo "Архив на внешнем накопителе не удалялся. Для удаления записей используйте --purge-archive или удалите каталог archive вручную."
  fi
}

cmd_status() {
  version="unknown"
  [ -f "$SHARE_DIR/VERSION" ] && version=$(cat "$SHARE_DIR/VERSION" 2>/dev/null || echo unknown)
  echo "Netcraze NVR Manager: $version"
  echo "Бинарник: $BIN $([ -x "$BIN" ] && echo '(установлен)' || echo '(не найден)')"
  echo "Конфигурация: $CONFIG_DIR $([ -d "$CONFIG_DIR" ] && echo '(есть)' || echo '(нет)')"
  if [ -x "$INIT" ]; then
    "$INIT" status || true
  else
    echo "Служба: init-скрипт не установлен"
  fi
  if [ -x "$BIN" ]; then
    root=$("$BIN" storage-root -config-dir "$CONFIG_DIR" 2>/dev/null || true)
    echo "Хранилище: ${root:-не задано}"
  fi
  echo "Автозапуск: $( [ -x "$INIT" ] && echo "$INIT (Entware rc.unslung)" || echo 'не настроен')"
}

case "$ACTION" in
  install) cmd_install_or_update 0 ;;
  update) cmd_install_or_update 1 ;;
  rollback) cmd_rollback ;;
  uninstall) cmd_uninstall ;;
  status) cmd_status ;;
  help|-h|--help) usage ;;
  *) usage; exit 1 ;;
esac
