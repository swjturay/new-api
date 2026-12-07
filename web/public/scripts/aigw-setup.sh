#!/usr/bin/env sh
set +x
set -eu
umask 077

SCRIPT_VERSION="2026.12.07"
TOMLI_WHEEL="tomli-2.2.1-py3-none-any.whl"
PYTHON_RELEASE="20260825"
PYTHON_VERSION="3.14.7+${PYTHON_RELEASE}"
PYTHON_CACHE_ROOT="${XDG_CACHE_HOME:-${HOME:-.}/.cache}/aigw/python/${PYTHON_VERSION}"

die() {
  printf '%s\n' "[aigw] 错误: $*" >&2
  exit 1
}

command -v curl >/dev/null 2>&1 || die "需要 curl 才能下载配置解析器"

download() {
  printf '%s\n' "[aigw] 正在下载 $3（单次超时 $4 秒，失败最多重试 2 次）" >&2
  download_url=$1
  download_dest=$2
  download_timeout=$4
  case "$download_url" in
    https://*) set -- --location --proto '=https' --proto-redir '=https' --tlsv1.2 ;;
    http://*)
      authority=${download_url#http://}
      authority=${authority%%[/?#]*}
      case "$authority" in
        localhost|127.0.0.1|'[::1]') ;;
        localhost:*|127.0.0.1:*|'[::1]:'*)
          case "${authority##*:}" in ''|*[!0-9]*) return 1 ;; esac
          ;;
        *) return 1 ;;
      esac
      set -- --proto '=http'
      ;;
    *) return 1 ;;
  esac
  if ! curl -q -fs "$@" --connect-timeout 10 \
    --max-time "$download_timeout" --retry 2 --retry-delay 1 --retry-max-time "$download_timeout" \
    --url "$download_url" -o "$download_dest.part"; then
    rm -f "$download_dest.part"
    return 1
  fi
  [ -s "$download_dest.part" ] || { rm -f "$download_dest.part"; return 1; }
  mv "$download_dest.part" "$download_dest"
}

usable_python() {
  "$1" -c 'import sys; raise SystemExit(0 if sys.version_info >= (3, 8) else 1)' >/dev/null 2>&1
}

find_python() {
  for candidate in python3 python; do
    if command -v "$candidate" >/dev/null 2>&1 && usable_python "$candidate"; then
      printf '%s\n' "[aigw] 使用系统 Python: $(command -v "$candidate")" >&2
      command -v "$candidate"
      return 0
    fi
  done
  return 1
}

runtime_spec() {
  os_name=$(uname -s)
  arch=$(uname -m)
  case "${os_name}:${arch}" in
    Linux:x86_64|Linux:amd64)
      PYTHON_ASSET="cpython-3.14.7+20260825-x86_64-unknown-linux-gnu-install_only.tar.gz"
      PYTHON_SHA256="d68dfa9c5d37afec0a4c8ffbf5c20d05d34492bd4561c94d7c3c7578e21a7f71"
      ;;
    Linux:aarch64|Linux:arm64)
      PYTHON_ASSET="cpython-3.14.7+20260825-aarch64-unknown-linux-gnu-install_only.tar.gz"
      PYTHON_SHA256="bd5e9541a62fd1143270a38c2c1cdb94c7a1015c6d104aefa9e12ab5f80370b2"
      ;;
    Darwin:x86_64)
      PYTHON_ASSET="cpython-3.14.7+20260825-x86_64-apple-darwin-install_only.tar.gz"
      PYTHON_SHA256="25fa61a196fee9b19e56a17ae68db40c11eabc57d0f3127bdded442651e14e80"
      ;;
    Darwin:arm64)
      PYTHON_ASSET="cpython-3.14.7+20260825-aarch64-apple-darwin-install_only.tar.gz"
      PYTHON_SHA256="4c4a4114bc35f9d76d194fd72f43d8375b2f30686ddfe6b40c9258cfe6c16e40"
      ;;
    *) die "暂不支持的系统架构: ${os_name} ${arch}" ;;
  esac
}

verify_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$1" | awk '{print $1}')
  elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "$1" | awk '{print $1}')
  else
    die "缺少 sha256sum 或 shasum，无法校验便携 Python"
  fi
  [ "$actual" = "$2" ]
}

try_download_python_source() {
  src_url=$1
  src_label=$2
  rm -f "$archive"
  if ! download "$src_url" "$archive" "$src_label" 180; then
    printf '%s\n' "[aigw] ${src_label}不可用，尝试下一个下载源" >&2
    return 1
  fi
  if ! verify_sha256 "$archive" "$PYTHON_SHA256"; then
    rm -f "$archive"
    printf '%s\n' "[aigw] ${src_label} SHA-256 校验失败，尝试下一个下载源" >&2
    return 1
  fi
  return 0
}

download_python() {
  runtime_spec
  mkdir -p "$PYTHON_CACHE_ROOT"
  archive="$temp_dir/python.tar.gz"
  # python3 is normally a symlink in python-build-standalone archives.
  python_path="$PYTHON_CACHE_ROOT/python/bin/python3"
  if ! usable_python "$python_path"; then
    printf '%s\n' "[aigw] 未找到可用的 Python 3.8+，准备便携运行时" >&2
    case "$PYTHON_ASSET" in
      *+*) python_asset_encoded="${PYTHON_ASSET%%+*}%2B${PYTHON_ASSET#*+}" ;;
      *) python_asset_encoded="$PYTHON_ASSET" ;;
    esac
    if ! try_download_python_source \
      "https://cdn.npmmirror.com/binaries/python-build-standalone/${PYTHON_RELEASE}/${python_asset_encoded}" \
      "便携 Python（npmmirror 镜像，首次运行需要）" \
      && ! try_download_python_source \
      "https://mirror.nju.edu.cn/github-release/astral-sh/python-build-standalone/${PYTHON_RELEASE}/${PYTHON_ASSET}" \
      "便携 Python（南京大学镜像，首次运行需要）" \
      && ! try_download_python_source \
      "https://github.com/astral-sh/python-build-standalone/releases/download/${PYTHON_RELEASE}/${PYTHON_ASSET}" \
      "便携 Python（GitHub 官方源，首次运行需要）"; then
      die "便携 Python 下载或校验失败；请检查网络，或安装 Python 3.8+ 后重试"
    fi
    tar -xzf "$archive" -C "$PYTHON_CACHE_ROOT" || die "便携 Python 解压失败"
    chmod -R u+rwX,go-rwx "$PYTHON_CACHE_ROOT"
  fi
  usable_python "$python_path" || die "便携 Python 解压后不可执行或版本不兼容"
  printf '%s\n' "$python_path"
}

# A positional URL takes precedence over environment defaults. With only
# flags, the Python helper can also perform maintenance without an API key.
case "${1:-}" in
  http://*|https://*)
    export AIGW_SETUP_ENDPOINT="$1"
    shift
    if [ -n "${1:-}" ] && [ "${1#-}" = "$1" ]; then
      export AIGW_SETUP_API_KEY="$1"
      shift
    fi
    ;;
esac
if [ -n "${1:-}" ] && [ "${1#-}" = "$1" ]; then
  export AIGW_SETUP_AGENT="$1"
  shift
fi
export AIGW_SETUP_AGENT="${AIGW_SETUP_AGENT:-codex}"

root=${AIGW_SETUP_ENDPOINT:-}
while [ "${root%/}" != "$root" ]; do root=${root%/}; done
root=${root%/v1}
root=${root%/v1beta}
helper_url=${AIGW_SETUP_PY_URL:-${root:+$root/scripts/aigw-setup.py}}
[ -n "$helper_url" ] || die "请设置 AIGW_SETUP_ENDPOINT 或 AIGW_SETUP_PY_URL"

temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/aigw-setup.XXXXXX")
trap 'rm -rf "$temp_dir"' 0
trap 'exit 1' HUP INT TERM
python_cmd=$(find_python || download_python)
helper="$temp_dir/aigw-setup.py"
printf '%s\n' "[aigw] 配置脚本版本: $SCRIPT_VERSION" >&2
download "$helper_url" "$helper" "配置解析器" 60 || die "配置解析器下载失败（请检查 HTTPS 或回环地址）"
if ! "$python_cmd" -c 'import tomllib' >/dev/null 2>&1; then
  helper_path=${helper_url%%[?#]*}
  download "${helper_path%/*}/$TOMLI_WHEEL" "$temp_dir/$TOMLI_WHEEL" "TOML 解析库（约 14 KiB，无需安装）" 60 || die "TOML 解析库下载失败"
fi

"$python_cmd" "$helper" "$@"
