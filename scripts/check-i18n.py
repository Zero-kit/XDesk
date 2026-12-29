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


native_format = re.compile(
    r"%%|%(?:\d+\$|\[\d+\])?[-+ #0']*(?:\d+|\*(?:\d+\$)?)?"
    r"(?:\.(?:\d+|\*(?:\d+\$)?)?)?(?:hh|ll|[hlztjL])?[diuoxXfFeEgGaAcsp@vwtbq]"
)
native_text_pair = re.compile(
    r'(?:Localized|XDText|XDString)\(\s*@?"((?:[^"\\]|\\.)*)"\s*,\s*@?"((?:[^"\\]|\\.)*)"\s*\)'
)


def check_native_viewer(path):
    source = "\n".join(
        "" if line.strip().startswith(("//", "*", "/*")) else line
        for line in path.read_text().splitlines()
    )
    for match in native_text_pair.finditer(source):
        left, right = match.groups()
        if not right or han.search(right) or native_format.findall(left) != native_format.findall(right):
            number = source.count("\n", 0, match.start()) + 1
            yield f"{path.name}:{number}: invalid translation or format parameters"

    # Preserve line numbers while removing the recognized translation pairs.
    source = native_text_pair.sub(lambda match: "\n" * match[0].count("\n"), source)
    for number, line in enumerate(source.splitlines(), 1):
        if re.search(r'"(?:[^"\\]|\\.)*[一-龥](?:[^"\\]|\\.)*"', line):
            yield f"{path.name}:{number}: unlocalized viewer string"


viewer = root / "server/internal/viewer"
for path in [*viewer.glob("*.c"), *viewer.glob("*.m"), *viewer.glob("*.go"), root / "server/cmd/xdesk-viewer/main.go"]:
    if not path.name.endswith("_test.go") and path.name != "locale.go":
        failures.extend(check_native_viewer(path))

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


for path in [root / "web/index.html", root / "web/src/index.css"]:
    if han.search(path.read_text()):
        failures.append(f"{path.name}: move user-facing Chinese to the translation catalog")

if failures:
    raise SystemExit("\n".join(failures))
print(f"Checked {len(en)} Android resources and desktop translations.")
