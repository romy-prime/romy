#!/usr/bin/env bash
set -euo pipefail
SRC="$(cd "$(dirname "$0")" && pwd)"
VSIX="$SRC/romy-vscode-0.1.0.vsix"

python3 "$SRC/build_vsix.py"

# Remove old manual symlinks so VS Code's extensions.json registration is spotless
rm -rf "$HOME/.vscode/extensions/romycore.romy-vscode-0.1.0" "$HOME/.vscode-oss/extensions/romycore.romy-vscode-0.1.0"

INSTALLED=0
for BIN in code codium code-oss; do
  if command -v "$BIN" >/dev/null 2>&1; then
    echo "Installing $VSIX via $BIN..."
    "$BIN" --install-extension "$VSIX" --force
    INSTALLED=1
  fi
done

if [ "$INSTALLED" -eq 0 ]; then
  echo "No code/codium CLI found in PATH. Install $VSIX manually via Extensions -> ... -> Install from VSIX."
  exit 1
fi

echo "Done! Reload VS Code (Ctrl+Shift+P -> Developer: Reload Window) — the </> Romy Code icon will appear on the left Activity Bar."
