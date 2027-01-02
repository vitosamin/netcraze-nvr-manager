#!/bin/sh
#
# Install Netcraze NVR Manager from the public GitHub release.
#
# Usage:
#   sh install-github.sh --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX [--storage PATH]
#
# The one-time key is sent to the activation server by install.sh. This script
# only downloads the release, verifies its SHA-256 and unpacks it.
#
set -eu

REPO=${NVR_REPO:-vitosamin/netcraze-nvr-manager}
KEY=""
STORAGE=""
VERSION=""
FORCE_ARCH=""
UPDATE=0
NO_DEPS=0
NO_START=0
SKIP_ARCH_CHECK=0
WORKDIR=""

say() { echo "==> $*"; }
die() { echo "ОШИБКА: $*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

cleanup() {
  case "${WORKDIR:-}" in
    "${TMPDIR:-/tmp}"/nvr-github.*) rm -rf "$WORKDIR" ;;
  esac
}
trap cleanup EXIT HUP INT TERM

usage() {
  cat <<EOF
Установка Netcraze NVR Manager с GitHub

Использование:
  $0 --key KEY [--storage PATH] [--version VERSION] [--arch ARCH]
     [--no-deps] [--no-start] [--skip-arch-check]
  $0 --update [--version VERSION] [--arch ARCH]
     [--no-deps] [--no-start] [--skip-arch-check]

Опции:
  --key KEY      одноразовый ключ установки (обязателен для установки)
  --update       обновить существующую установку без ключа
  --storage PATH путь к внешнему накопителю
  --version V    версия релиза, например 0.1.4 (по умолчанию последний релиз)
  --arch ARCH    arm64, armv7, mipsel или amd64 (по умолчанию определяется сам)
  --no-deps      не устанавливать пакеты Entware через opkg
  --no-start     не запускать службу после установки
  --skip-arch-check  пропустить проверку архитектуры (только для стенда)

Скрипт скачивает релиз с GitHub, проверяет SHA-256, распаковывает архив и
запускает install.sh. При установке установщик проверяет одноразовый ключ на
сервере активации и списывает его. При обновлении ключ не нужен.
EOF
}

require_value() {
  [ "$#" -ge 2 ] || die "для $1 нужно значение"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --key) require_value "$@"; KEY=$2; shift 2 ;;
    --storage) require_value "$@"; STORAGE=$2; shift 2 ;;
    --version) require_value "$@"; VERSION=$2; shift 2 ;;
    --arch) require_value "$@"; FORCE_ARCH=$2; shift 2 ;;
    --update) UPDATE=1; shift ;;
    --no-deps) NO_DEPS=1; shift ;;
    --no-start) NO_START=1; shift ;;
    --skip-arch-check) SKIP_ARCH_CHECK=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "неизвестный параметр: $1. Смотрите $0 --help" ;;
  esac
done

if [ "$UPDATE" = "0" ]; then
  [ -n "$KEY" ] || die "нужен одноразовый ключ: --key NVR-XXXX-XXXX-XXXX-XXXX-XXXX. Для обновления используйте --update."
fi
if [ -n "$KEY" ]; then
  case "$KEY" in
    *[!A-Za-z0-9-]*) die "ключ должен состоять из латинских букв, цифр и дефисов" ;;
  esac
fi
if [ "$UPDATE" = "1" ] && [ -n "$STORAGE" ]; then
  die "--storage используется только при установке, не при обновлении"
fi
if [ -n "$VERSION" ]; then
  case "$VERSION" in
    *[!0-9A-Za-z._-]*) die "некорректная версия: $VERSION" ;;
  esac
fi

detect_arch() {
  if [ -n "$FORCE_ARCH" ]; then
    echo "$FORCE_ARCH"
    return 0
  fi
  if [ -r /opt/etc/opkg.conf ]; then
    for pair in aarch64-k3.10:arm64 armv7sf-k3.2:armv7 mipselsf-k3.4:mipsel; do
      repo=${pair%%:*}
      arch=${pair##*:}
      if grep -q "$repo" /opt/etc/opkg.conf 2>/dev/null; then
        echo "$arch"
        return 0
      fi
    done
  fi
  case "$(uname -m 2>/dev/null || echo unknown)" in
    aarch64|arm64) echo arm64 ;;
    armv7l|armv7) echo armv7 ;;
    mips*) echo mipsel ;;
    x86_64|amd64) echo amd64 ;;
    *) echo unknown ;;
  esac
}

fetch() {
  url=$1
  out=$2
  if have curl; then
    tool=curl
  elif have wget; then
    tool=wget
  else
    die "нужен curl или wget для скачивания релиза"
  fi
  attempt=0
  while [ "$attempt" -lt 3 ]; do
    attempt=$((attempt + 1))
    if [ "$tool" = curl ]; then
      curl -fsSL --connect-timeout 15 --max-time 300 "$url" -o "$out" && return 0
    else
      wget -q -O "$out" "$url" && return 0
    fi
    if [ "$attempt" -lt 3 ]; then
      echo "Повтор загрузки ($attempt/3): $url" >&2
      sleep 2
    fi
  done
  return 1
}

ARCH=$(detect_arch)
case "$ARCH" in
  arm64|armv7|mipsel|amd64) ;;
  *) die "не удалось определить архитектуру. Укажите --arch arm64, --arch armv7 или --arch mipsel (uname -m: $(uname -m 2>/dev/null || echo unknown))" ;;
esac

if [ -n "${NVR_RELEASE_BASE:-}" ]; then
  BASE=${NVR_RELEASE_BASE%/}
elif [ -n "$VERSION" ]; then
  BASE="https://github.com/$REPO/releases/download/v$VERSION"
else
  BASE="https://github.com/$REPO/releases/latest/download"
fi

WORKDIR="${TMPDIR:-/tmp}/nvr-github.$$"
umask 077
mkdir "$WORKDIR" || die "не удалось создать временный каталог $WORKDIR"

say "Скачиваю список файлов релиза"
fetch "$BASE/SHA256SUMS" "$WORKDIR/SHA256SUMS" || die "не удалось скачать SHA256SUMS с $BASE. Проверьте интернет и доступ к GitHub."

suffix="_linux_${ARCH}.tar.gz"
line=$(awk -v s="$suffix" 'substr($2, length($2)-length(s)+1) == s && $2 ~ /^netcraze-nvr_/ {print; exit}' "$WORKDIR/SHA256SUMS")
[ -n "$line" ] || die "в релизе не найден архив для архитектуры $ARCH"
want_hash=$(printf '%s\n' "$line" | awk '{print $1}')
archive_name=$(printf '%s\n' "$line" | awk '{print $2}')

say "Скачиваю $archive_name"
fetch "$BASE/$archive_name" "$WORKDIR/$archive_name" || die "не удалось скачать $archive_name"

if have sha256sum; then
  got_hash=$(sha256sum "$WORKDIR/$archive_name" | awk '{print $1}')
  [ "$got_hash" = "$want_hash" ] || die "SHA-256 архива не совпал. Скачивание повреждено или файл подменён."
  say "SHA-256 проверен"
else
  echo "ВНИМАНИЕ: sha256sum не найден, контрольная сумма архива не проверена." >&2
fi

mkdir -p "$WORKDIR/src" || die "не удалось создать каталог для распаковки"
tar -xzf "$WORKDIR/$archive_name" -C "$WORKDIR/src" || die "не удалось распаковать архив"
[ -f "$WORKDIR/src/install.sh" ] || die "в архиве нет install.sh"

if [ "$UPDATE" = "1" ]; then
  set -- update
else
  set -- install --key "$KEY"
  [ -n "$STORAGE" ] && set -- "$@" --storage "$STORAGE"
fi
[ "$NO_DEPS" = "1" ] && set -- "$@" --no-deps
[ "$NO_START" = "1" ] && set -- "$@" --no-start
[ "$SKIP_ARCH_CHECK" = "1" ] && set -- "$@" --skip-arch-check

if [ "$UPDATE" = "1" ]; then
  say "Запускаю обновление"
else
  say "Запускаю установку"
fi
(cd "$WORKDIR/src" && ./install.sh "$@")
