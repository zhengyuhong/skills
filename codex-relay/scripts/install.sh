#!/bin/sh
# Install a release, a verified offline download, or the current Makefile build.
set -eu
umask 077
: "${HOME:?HOME is required}"

fail() { printf '%s\n' "$*" >&2; exit 1; }
source=release
personal=no
client=doubao
while [ "$#" -gt 0 ]; do
    case "$1" in
        --workbuddy) client=workbuddy ;;
        --personal) personal=yes ;;
        --from)
            [ "$source" = release ] && [ "$#" -gt 1 ] && [ -d "$2" ] || fail '请指定包含 ZIP 和 SHA256SUMS 的目录'
            source=offline
            files=$2
            shift ;;
        --build)
            [ "$source" = release ] || fail '只能选择一种安装来源'
            source=build ;;
        *) fail '用法：sh install.sh [--from 目录] [--personal | --workbuddy]' ;;
    esac
    shift
done
case "$(uname -sm)" in
    "Darwin arm64") target=darwin-arm64 ;;
    "Darwin x86_64") target=darwin-amd64 ;;
    "Linux aarch64"|"Linux arm64") target=linux-arm64 ;;
    "Linux x86_64") target=linux-amd64 ;;
    *) fail "没有匹配的安装包 $(uname -sm)" ;;
esac

pkg=codex-relay-$target.zip
base=https://github.com/zhengyuhong/skills/releases/download/v1.0.0
root=$HOME/.agents
if [ "$client" = workbuddy ]; then
    [ "$personal" = no ] || fail '个人上传仅适用于豆包'
    [ "$source" != release ] || fail 'WorkBuddy 请使用 make install-workbuddy 或 --workbuddy --from 目录'
    root=$HOME/.workbuddy
elif [ "$personal" = yes ]; then
    root=$HOME/.local
fi
mkdir -p "$root"
work=$(mktemp -d "$root/.relay-install.XXXXXXXX")
backup=
cleanup() {
    if [ -n "$backup" ] && [ -d "$backup" ] && [ ! -e "$dest" ]; then
        mv "$backup" "$dest"
    fi
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
stage=$work/codex-relay
mkdir -p "$stage/scripts"

if [ "$source" = build ]; then
    # The Makefile runs this from scripts/ after building the native executable.
    install -m 644 ../SKILL.md "$stage/SKILL.md"
    install -m 755 "bin/$target/scripts/codex-relay" "$stage/scripts/codex-relay"
else
    if [ "$source" = release ]; then
        for file in "$pkg" SHA256SUMS; do
            curl -fsSL --retry 3 -o "$work/$file" "$base/$file"
        done
    else
        cp "$files/$pkg" "$files/SHA256SUMS" "$work/"
    fi
    (
        cd "$work"
        awk -v f="$pkg" 'NF == 2 && $2 == f { print $1 "  " f; n++ } END { exit (n != 1) }' SHA256SUMS > check.txt ||
            fail "校验清单中需要唯一的 $pkg 记录"
        if command -v shasum >/dev/null 2>&1; then
            shasum -a 256 -c check.txt
        else
            sha256sum -c check.txt
        fi
        unzip -p "$pkg" SKILL.md > codex-relay/SKILL.md
        unzip -p "$pkg" scripts/codex-relay > codex-relay/scripts/codex-relay
        chmod 755 codex-relay/scripts/codex-relay
    )
fi
grep -qx 'name: codex-relay' "$stage/SKILL.md" || fail '技能名称不匹配'
capabilities=$("$stage/scripts/codex-relay" capabilities)
if [ "$client" = workbuddy ]; then
    # Older Doubao ZIPs have the same filename and version.
    grep -Fq '.workbuddy/skills/codex-relay/' "$stage/SKILL.md" &&
        printf '%s\n' "$capabilities" | grep -Fq '"thread timeline"' &&
        printf '%s\n' "$capabilities" | grep -Fq '"--view?"' ||
        fail '安装包缺少 WorkBuddy 规则或会话查询能力，请使用当前源码重新打包'
fi

if [ "$personal" = yes ]; then
    mkdir -p "$root/bin"
    dest=$root/bin/codex-relay
    [ ! -d "$dest" ] || fail "$dest 是目录，已停止安装"
    if [ "$source" = build ]; then
        zip=$PWD/dist/$pkg
    else
        mkdir -p "$HOME/Downloads"
        zip=$(mktemp -d "$HOME/Downloads/codex-relay.XXXXXXXX")/$pkg
        cp "$work/$pkg" "$zip"
    fi
    mv -f "$stage/scripts/codex-relay" "$dest"
    printf '个人版备用程序 %s\n请上传 %s\n' "$dest" "$zip"
    exit 0
fi

mkdir -p "$root/skills"
dest=$root/skills/codex-relay
[ ! -L "$dest" ] || fail "目标是符号链接，请先核对 $dest"
if [ -e "$dest" ]; then
    [ -f "$dest/SKILL.md" ] && grep -qx 'name: codex-relay' "$dest/SKILL.md" ||
        fail "目标已有其他内容，已保留 $dest"
    if [ -x "$dest/scripts/codex-relay" ] && [ ! -L "$dest/scripts" ] &&
        [ ! -L "$dest/scripts/codex-relay" ] && cmp -s "$stage/SKILL.md" "$dest/SKILL.md" &&
        cmp -s "$stage/scripts/codex-relay" "$dest/scripts/codex-relay"; then
        printf '已是相同版本 %s\n' "$dest"
        exit 0
    fi
    # Keep the old copy outside the directory scanned by skill loaders.
    backup=$(mktemp -d "$root/relay-backup.XXXXXXXX")/codex-relay
    mv "$dest" "$backup"
    printf '旧版备份 %s\n' "$backup"
fi
mv "$stage" "$dest"
printf '本地技能已安装 %s\n' "$dest"
if [ "$client" = workbuddy ]; then
    printf '请在 WorkBuddy 新建任务，选择 Codex Relay。\n'
else
    printf '请在豆包工作新建「本地电脑」任务，选择 Codex Relay。\n'
fi
