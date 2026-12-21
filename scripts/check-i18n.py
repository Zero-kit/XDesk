"""Validate Android resources and native UI literals without a platform SDK."""
from pathlib import Path
import json
import plistlib
import re
import xml.etree.ElementTree as ET

root = Path(__file__).resolve().parents[1]
android = root / "mobile/android/app/src/main"
han = re.compile(r"[一-龥]")
failures = []


def strings(folder):
    elements = ET.parse(android / f"res/{folder}/strings.xml").findall("string")
    entries = {item.attrib["name"]: item.text or "" for item in elements}
    if len(entries) != len(elements):
        failures.append(f"{folder}: duplicate string key")
    return entries


en, zh = strings("values"), strings("values-zh")
for key in en.keys() | zh.keys():
    pair = [lang.get(key, "").strip('" ') for lang in (en, zh)]
    if not all(pair) or (han.search(pair[0]) and key != "language_chinese"):
        failures.append(f"{key}: missing Android translation")
    formats = [sorted(re.findall(r"%(?:\d+\$)?(?:\.\d+)?[dfs]", s)) for s in pair]
    if formats[0] != formats[1]:
        failures.append(f"{key}: parameter mismatch")


for path in (android / "java").rglob("*.kt"):
    for number, line in enumerate(path.read_text().splitlines(), 1):
        if not line.strip().startswith(("//", "*", "/*")) and re.search(r'"[^"]*[一-龥][^"]*"', line):
            failures.append(f"{path.name}:{number}: use an Android resource")


viewer = root / "server/internal/viewer"
for path in [*viewer.glob("*.m"), *viewer.glob("*.go"), root / "server/cmd/xdesk-viewer/main.go"]:
    if path.name.endswith("_test.go") or path.name in ("locale.go", "file_manager_locale.go"):
        continue
    for number, line in enumerate(path.read_text().splitlines(), 1):
        if line.strip().startswith(("//", "*", "/*")):
            continue
        for left, right in re.findall(r'(?:Localized|XDText|XDString)\(@?"([^"]*)", @?"([^"]*)"\)', line):
            if not right or han.search(right) or re.findall(r"%[a-z@%]", left) != re.findall(r"%[a-z@%]", right):
                failures.append(f"{path.name}:{number}: invalid translation or format parameters")
        if re.search(r'"[^"]*[一-龥][^"]*"', line) and not re.search(r"(?:Localized|XDText|XDString)\(", line):
            failures.append(f"{path.name}:{number}: unlocalized viewer string")

desktop = root / "client/src-tauri"
for path in (desktop / "src").rglob("*.rs"):
    if path.name == "i18n.rs":
        continue
    source = path.read_text()
    # Match the first argument even if rustfmt puts it on a separate line.
    source = re.sub(r'(?:i18n::text|localized_format!)\(\s*"(?:[^"\\]|\\.)*"\s*,', '(', source)
    for line in source.splitlines():
        if not line.strip().startswith("//") and re.search(r'"[^"]*[一-龥][^"]*"', line):
            failures.append(f"{path.name}: unlocalized Rust string: {line.strip()}")


plist = plistlib.loads((desktop / "Info.plist").read_bytes())
bundle = json.loads((desktop / "tauri.conf.json").read_text())["bundle"]["macOS"]["files"]
for lang in ("en", "zh-Hans"):
    key = f"Resources/{lang}.lproj/InfoPlist.strings"
    if key not in bundle:
        failures.append(f"macOS bundle missing {key}")
        continue
    content = (desktop / bundle[key]).read_text()
    labels = dict(re.findall(r'^"(\w+)"\s*=\s*"(.+)"\s*;', content, re.M))
    for name in plist:
        if not name.endswith("UsageDescription"):
            continue
        value = labels.get(name, "")
        if not value or bool(han.search(value)) != (lang == "zh-Hans"):
            failures.append(f"{key}: missing translation for {name}")
        if lang == "en" and value != plist[name]:
            failures.append(f"Info.plist: default does not match English for {name}")


for path in [viewer / "filemanager.html", root / "web/index.html", root / "web/src/index.css"]:
    if han.search(path.read_text()):
        failures.append(f"{path.name}: move user-facing Chinese to the translation catalog")

if failures:
    raise SystemExit("\n".join(failures))
print(f"Checked {len(en)} Android resources and desktop translations.")
