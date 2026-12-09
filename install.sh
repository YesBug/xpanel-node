#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077

version=v0.1.1
release_url="https://github.com/YesBug/xpanel-node/releases/download/$version"
service=xpanel-node.service
config_dir=/etc/xpanel-node
config="$config_dir/config.yml"
credentials="$config_dir/credentials.env"
binary=/usr/local/bin/xpanel-node
unit="/etc/systemd/system/$service"
panel=
machine_id=
token=
kernel=xray

die() { printf '%s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'HELP'
在使用 systemd 的 Linux 服务器上安装或更新 xpanel-node。
  sudo bash install.sh
  sudo bash install.sh --panel https://panel.example.com --machine-id 1
可选参数 --kernel xray|singbox（首次安装默认 xray）。
从终端隐藏输入 Machine Token。已安装时，重新执行会保留配置并更新程序。
HELP
}
while (($#)); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --panel|--machine-id|--kernel)
      [[ $# -ge 2 && -n "$2" && "$2" != --* ]] || die "$1 缺少参数。"
      case "$1" in
        --panel) panel=$2 ;;
        --machine-id) machine_id=$2 ;;
        --kernel) kernel=$2 ;;
      esac
      shift 2 ;;
    *) die "未知参数 $1。使用 --help 查看用法。" ;;
  esac
done

[[ $(uname -s) == Linux && $EUID -eq 0 ]] || die '请用 root 或 sudo 在 Linux 服务器上运行。'
for tool in curl sha256sum systemctl flock install; do
  command -v "$tool" >/dev/null || die "缺少 $tool。"
done
[[ -d /run/systemd/system ]] || die '此安装方式需要运行中的 systemd。'
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die '支持的架构为 Linux AMD64 和 ARM64。' ;;
esac
case "$kernel" in xray|singbox) ;; *) die '核心请选择 xray 或 singbox。' ;; esac
exec 9>/run/xpanel-node-install.lock
flock -n 9 || die '另一个节点安装正在进行。'
if systemctl is-active --quiet xboard-node.service || systemctl is-enabled --quiet xboard-node.service 2>/dev/null; then
  die '检测到旧 xboard-node 服务。请先在维护窗口迁移现有配置并停用旧服务，再执行安装。'
fi

mkdir -p /usr/local/bin
fresh=false
if [[ -e "$config" ]]; then
  [[ -f "$config" ]] || die "配置路径不是普通文件：$config"
  [[ -z "$panel" && -z "$machine_id" ]] || printf '已找到 %s，沿用本机原有的机器绑定。\n' "$config"
else
  [[ ! -e "$credentials" ]] || die "已有 $credentials，请先恢复对应的 config.yml。"
  fresh=true
  [[ -n "$panel" ]] || read -rp '面板地址（例如 https://panel.example.com） ' panel </dev/tty
  [[ -n "$machine_id" ]] || read -rp '托管机器 ID ' machine_id </dev/tty
  [[ "$panel" =~ ^https?://([a-zA-Z0-9.-]+|\[[a-fA-F0-9:]+\])(:[0-9]{1,5})?/?$ ]] || die '面板地址应为 http(s) 根地址。'
  [[ "$machine_id" =~ ^[1-9][0-9]*$ ]] || die '机器 ID 需要正整数。'
  read -rsp 'Machine Token（输入隐藏） ' token </dev/tty
  printf '\n'
  [[ "$token" =~ ^[a-zA-Z0-9_-]+$ ]] || die 'Machine Token 格式错误。'
fi

work=$(mktemp -d)
staged_binary=
staged_unit=
cleanup() {
  rm -rf -- "$work"
  [[ -z "$staged_binary" ]] || rm -f -- "$staged_binary"
  [[ -z "$staged_unit" ]] || rm -f -- "$staged_unit"
}
trap cleanup EXIT
asset="xpanel-node-linux-$arch"
fetch() { curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 "$release_url/$1" -o "$work/$1"; }
fetch SHA256SUMS
fetch "$asset"
fetch "$service"
for name in "$asset" "$service"; do
  # Match a single exact filename and digest before invoking sha256sum.
  hash=$(awk -v name="$name" '$2 == name && NF == 2 {print $1}' "$work/SHA256SUMS")
  [[ "$hash" =~ ^[a-f0-9]{64}$ ]] || die "缺失或重复的校验值：$name"
  (cd "$work" && printf '%s  %s\n' "$hash" "$name" | sha256sum -c -)
done
staged_binary=$(mktemp "/usr/local/bin/.xpanel-node.XXXXXX")
install -m 0755 "$work/$asset" "$staged_binary"
reported=$("$staged_binary" -v)
[[ "$reported" == "xpanel-node $version (built "* ]] || die '安装包版本不符。'

if [[ "$fresh" == true ]]; then
  install -d -m 0700 "$config_dir"
  printf 'kernel:\n  type: %s\npanel:\n  url: "%s"\nmachine:\n  machine_id: %s\n  token_env: MACHINE_TOKEN\n' "$kernel" "${panel%/}" "$machine_id" > "$work/config.yml"
  printf 'MACHINE_TOKEN=%s\n' "$token" > "$work/credentials.env"
  unset token
  install -m 0600 "$work/config.yml" "$config"
  if ! install -m 0600 "$work/credentials.env" "$credentials"; then
    rm -f "$config"
    die '无法写入凭证，请检查文件系统并重试。'
  fi
fi

was_active=false
was_enabled=false
if systemctl is-active --quiet "$service"; then was_active=true; fi
if systemctl is-enabled --quiet "$service" 2>/dev/null; then was_enabled=true; fi
if [[ -e "$binary" ]]; then cp -pL "$binary" "$work/old-binary"; fi
if [[ -e "$unit" ]]; then cp -pL "$unit" "$work/old-unit"; fi
staged_unit=$(mktemp "/etc/systemd/system/.xpanel-node.XXXXXX")
install -m 0644 "$work/$service" "$staged_unit"
if mv -f "$staged_binary" "$binary" && mv -f "$staged_unit" "$unit" &&
   systemctl daemon-reload && systemctl enable "$service" &&
   systemctl restart "$service" && sleep 1 && systemctl is-active --quiet "$service"; then
  printf '已启动 %s。查看服务日志：journalctl -u %s -n 50\n' "$reported" "$service"
else
  if [[ "$was_enabled" == false ]]; then systemctl disable "$service" >/dev/null 2>&1 || true; fi
  systemctl stop "$service" >/dev/null 2>&1 || true
  if [[ -f "$work/old-binary" ]]; then install -m 0755 "$work/old-binary" "$binary"; else rm -f "$binary"; fi
  if [[ -f "$work/old-unit" ]]; then install -m 0644 "$work/old-unit" "$unit"; else rm -f "$unit"; fi
  systemctl daemon-reload
  if [[ "$was_active" == true ]]; then systemctl start "$service"; fi
  die '启动失败，已还原程序和服务文件。配置已保留，可查看 journalctl -u xpanel-node 后重试。'
fi
