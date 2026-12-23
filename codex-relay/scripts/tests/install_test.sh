#!/bin/sh
# Exercise a packaged skill without network access or a real Codex account.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/test home"
mkdir -p "$tmp/pkg/scripts" "$tmp/stubs"
printf '%s\n' '#!/bin/sh' 'echo "Linux x86_64"' > "$tmp/stubs/uname"
chmod +x "$tmp/stubs/uname"
export PATH="$tmp/stubs:$PATH"
pkg=codex-relay-linux-amd64.zip
fallback=$HOME/.local/bin/codex-relay
cp ../SKILL.md "$tmp/pkg/SKILL.md"
printf '%s\n' '#!/bin/sh' '[ "$1" = capabilities ]' > "$tmp/pkg/scripts/codex-relay"

package_fixture() {
    (cd "$tmp/pkg" && zip -q - SKILL.md scripts/codex-relay > "../$pkg")
    (cd "$tmp" && shasum -a 256 "$pkg" > SHA256SUMS)
}
install_fixture() { sh install.sh --from "$tmp" "$@"; }
expect_failure() {
    label=$1
    shift
    if install_fixture "$@" >/dev/null 2>&1; then echo "Unexpected successful installation: $label" >&2; exit 1; fi
}
package_fixture
install_fixture --personal
test -x "$fallback"
cmp "$tmp/$pkg" "$HOME"/Downloads/*/"$pkg"
test ! -e "$HOME/.agents/skills/codex-relay"
export HOME="$tmp/local home"
skill=$HOME/.agents/skills/codex-relay
runner=$skill/scripts/codex-relay
install_fixture
test -x "$runner"
test ! -e "$HOME/.local/bin/codex-relay"
cmp "$tmp/pkg/SKILL.md" "$skill/SKILL.md"
install_fixture
test ! -e "$HOME"/.agents/relay-backup.*
cp "$tmp/SHA256SUMS" "$tmp/check"
cat "$tmp/check" >> "$tmp/SHA256SUMS"
expect_failure 'ambiguous manifest'
echo 'wrong checksum' >> "$tmp/$pkg"
cp "$tmp/check" "$tmp/SHA256SUMS"
expect_failure 'modified ZIP'
echo 'exit 1' >> "$tmp/pkg/scripts/codex-relay"
package_fixture
expect_failure 'failed capabilities'
"$runner" capabilities
cat > "$tmp/pkg/scripts/codex-relay" <<'STUB'
#!/bin/sh
echo '{"commands":[{"command":"thread timeline"},{"command":"thread list","options":["--view?"]}]}'
STUB
echo 'updated' >> "$tmp/pkg/SKILL.md"
package_fixture
install_fixture
cmp "$tmp/pkg/SKILL.md" "$skill/SKILL.md"
cmp "$tmp/pkg/scripts/codex-relay" "$runner"
test -x "$HOME"/.agents/relay-backup.*/codex-relay/scripts/codex-relay
mv "$skill" "$tmp/target"
ln -s "$tmp/target" "$skill"
expect_failure symlink
test -L "$skill"
export HOME="$tmp/occupied"
mkdir -p "$HOME/.agents/skills/codex-relay"
echo custom > "$HOME/.agents/skills/codex-relay/SKILL.md"
expect_failure 'unrelated skill'
grep -qx custom "$HOME/.agents/skills/codex-relay/SKILL.md"
export HOME="$tmp/local home"
expect_failure 'personal upload for WorkBuddy' --personal --workbuddy
install_fixture --workbuddy
wb=$HOME/.workbuddy/skills/codex-relay
cmp "$skill/SKILL.md" "$wb/SKILL.md"
cmp "$runner" "$wb/scripts/codex-relay"
test -x "$wb/scripts/codex-relay"
test -L "$skill"
grep -qx updated "$skill/SKILL.md"
install_fixture --workbuddy
test ! -e "$HOME"/.workbuddy/relay-backup.*
printf '%s\n' '#!/bin/sh' 'echo "{}"' > "$tmp/pkg/scripts/codex-relay"
package_fixture
expect_failure 'old relay binary' --workbuddy
cp "$runner" "$tmp/pkg/scripts/codex-relay"
printf '%s\n' '---' 'name: codex-relay' '---' > "$tmp/pkg/SKILL.md"
package_fixture
expect_failure 'Doubao-only skill' --workbuddy
cmp "$runner" "$wb/scripts/codex-relay"
cmp "$skill/SKILL.md" "$wb/SKILL.md"
test ! -e "$HOME"/.workbuddy/relay-backup.*
echo "Installer tests passed"
