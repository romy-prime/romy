#!/usr/bin/env python3
"""Packages extensions/romy-vscode into a standard VS Code / VSCodium .vsix archive."""

from __future__ import annotations

import json
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent
PKG = json.loads((ROOT / "package.json").read_text(encoding="utf-8"))
NAME = PKG["name"]
PUB = PKG["publisher"]
VER = PKG["version"]
DISP = PKG["displayName"]
DESC = PKG["description"]

CONTENT_TYPES = """<?xml version="1.0" encoding="utf-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension=".json" ContentType="application/json"/>
  <Default Extension=".js" ContentType="application/javascript"/>
  <Default Extension=".svg" ContentType="image/svg+xml"/>
  <Default Extension=".md" ContentType="text/markdown"/>
  <Default Extension=".vsixmanifest" ContentType="text/xml"/>
</Types>
"""

MANIFEST = f"""<?xml version="1.0" encoding="utf-8"?>
<PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011">
  <Metadata>
    <Identity Language="en-US" Id="{NAME}" Version="{VER}" Publisher="{PUB}"/>
    <DisplayName>{DISP}</DisplayName>
    <Description xml:space="preserve">{DESC}</Description>
    <Categories>AI,Programming Languages,SCM Providers</Categories>
  </Metadata>
  <Installation>
    <InstallationTarget Id="Microsoft.VisualStudio.Code"/>
  </Installation>
  <Dependencies/>
  <Assets>
    <Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/>
  </Assets>
</PackageManifest>
"""


def main() -> None:
    out_vsix = ROOT / f"{NAME}-{VER}.vsix"
    files = ["package.json", "extension.js", "media/romy-icon.svg"]
    with zipfile.ZipFile(out_vsix, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("[Content_Types].xml", CONTENT_TYPES)
        zf.writestr("extension.vsixmanifest", MANIFEST)
        for rel in files:
            src = ROOT / rel
            zf.write(src, f"extension/{rel}")
    print(f"Built {out_vsix} ({out_vsix.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
