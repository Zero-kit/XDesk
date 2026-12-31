#!/usr/bin/env python3
"""Generate GitHub Release notes for a given git tag from commit history."""

import argparse
import json
from pathlib import Path
import re
import subprocess
import sys

from release_metadata import semver


DEFAULT_REPO = json.loads((Path(__file__).resolve().parents[1] / "config/release.json").read_text(encoding="utf-8"))["githubRepo"]


def git(*args: str) -> str:
    res = subprocess.run(
        ["git", *args],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if res.returncode != 0:
        return ""
    return res.stdout.strip()


def find_prev_tag(tag: str) -> str:
    current = semver(tag)
    if current is None:
        return ""
    # Git's version sort puts v1.2.3 before v1.2.3-dev.1. Stable notes
    # compare against the last stable tag, previews against the last build.
    tags = git("tag", "--list", "v*").splitlines()
    earlier = [(version, name) for name in tags if (version := semver(name))
               and version < current and (current.prerelease is not None or version.prerelease is None)]
    return max(earlier)[1] if earlier else ""


def clean_release_subject(subject: str) -> str:
    m = re.match(r"^chore\(release\):\s*v?[0-9A-Za-z._-]+\s*[—–-]+\s*(.+)$", subject.strip())
    if m:
        return m.group(1).strip()
    return subject.strip()


def public_commit_body(body: str) -> str:
    # Also handle a folded value on following indented lines.
    return re.sub(
        r"^(?:Verified-From|Release-Hotfix)[ \t]*:[^\n]*(?:\n[ \t]+[^\n]*)*\n?",
        "", body, flags=re.IGNORECASE | re.MULTILINE,
    ).strip()


def download_section(tag: str, repo: str) -> str:
    version = tag.removeprefix("v")
    desktop = f"XDesk_{version}"
    base = f"https://github.com/{repo}/releases/download/{tag}"

    def link(label: str, name: str) -> str:
        return f"[{label}]({base}/{name})"

    windows = " · ".join([
        link("安装程序 (.exe)", f"{desktop}_x64-setup.exe"),
        link("企业部署 (.msi)", f"{desktop}_x64_en-US.msi"),
    ])
    linux = " · ".join([
        link("Debian / Ubuntu (.deb)", f"{desktop}_amd64.deb"),
        link("Fedora / RHEL (.rpm)", f"XDesk-{version}-1.x86_64.rpm"),
        link("AppImage", f"{desktop}_amd64.AppImage"),
    ])
    servers = " · ".join([
        link("Windows x64", "xdesk-server-windows-amd64.exe"),
        link("macOS Apple 芯片", "xdesk-server-darwin-arm64"),
        link("Linux x64", "xdesk-server-linux-amd64"),
        link("Linux ARM64", "xdesk-server-linux-arm64"),
    ])
    return "\n".join([
        "### 客户端下载",
        "",
        f"- **Windows x64** · {windows}",
        f"- **macOS（Apple 芯片）** · {link('磁盘映像 (.dmg)', f'{desktop}_aarch64.dmg')}",
        f"- **Linux x64** · {linux}",
        f"- **Android** · {link('安装包 (.apk)', f'XDesk-android-{tag}.apk')}",
        "",
        "### 服务端下载",
        "",
        servers,
    ])


def build_notes(tag: str, repo: str) -> str:
    owner = repo.split("/")[0].lower() if "/" in repo else DEFAULT_REPO.split("/")[0].lower()
    prev_tag = find_prev_tag(tag)

    tag_subject = git("log", "-1", "--format=%s", tag)
    tag_body = public_commit_body(git("log", "-1", "--format=%b", tag))
    tag_sha = git("rev-parse", "--short", f"{tag}^{{commit}}")

    rev_range = f"{prev_tag}..{tag}" if prev_tag else tag
    raw_commits = git("log", "--format=%h%x1f%s", rev_range)
    commits = []
    for line in raw_commits.splitlines():
        if "\x1f" not in line:
            continue
        sha, subj = line.split("\x1f", 1)
        commits.append((sha.strip(), subj.strip()))

    lines = [f"## XDesk `{tag}`", ""]
    release = json.loads(git("show", f"{tag}:config/release.json") or "{}")
    if release.get("important") is True:
        reason = release.get("importantReason")
        metadata = {"important": True}
        if isinstance(reason, str) and reason.strip():
            metadata["important_reason"] = reason.strip()[:240]
        # Keep the machine-readable marker outside the visible release notes.
        marker = json.dumps(metadata, ensure_ascii=True).replace("-", r"\u002d")
        lines.extend([f"<!-- xdesk-update: {marker} -->", ""])

    summary = clean_release_subject(tag_subject)
    if summary and summary != tag_subject:
        lines.append(f"> {summary}")
        lines.append("")

    lines.extend([download_section(tag, repo), "", "### 更新内容"])
    if tag_body:
        lines.append(tag_body)
        other_commits = [(sha, subj) for sha, subj in commits if sha != tag_sha]
        if other_commits:
            lines.append("")
            lines.append("<details>")
            lines.append("<summary>本版本包含的其他提交</summary>")
            lines.append("")
            for sha, subj in other_commits:
                lines.append(f"- {subj} (`{sha}`)")
            lines.append("")
            lines.append("</details>")
    elif commits:
        for sha, subj in commits:
            display = clean_release_subject(subj)
            lines.append(f"- {display} (`{sha}`)")
    else:
        lines.append(f"- 发布 `{tag}`")

    if prev_tag and repo:
        lines.append("")
        lines.append(
            f"**完整变更对比**：[`{prev_tag}...{tag}`](https://github.com/{repo}/compare/{prev_tag}...{tag})"
        )

    lines.extend(
        [
            "",
            "### 快速部署服务端",
            "```bash",
            "docker run -d --name xdesk-server --restart unless-stopped \\",
            "  -p 8080:8080/tcp \\",
            "  -e XDESK_DISABLE_TURN=true \\",
            "  -v xdesk-data:/app/data \\",
            f"  ghcr.io/{owner}/xdesk-server:{tag.removeprefix('v')}",
            "```",
            "",
            "### 升级与备份",
            "",
            "先在原部署执行被控端兼容性预检。旧主机需要在本机重新确认同账号授权，无人值守时请先安排现场恢复。",
            f"可使用本版服务端程序执行 `./xdesk-server --check-upgrade data/xdesk.db`。详见[升级与恢复](https://github.com/{repo}/blob/{tag}/docs/deployment.md#升级与数据备份)。",
            "升级前请为服务端 SQLite 数据库做一致性备份。将数据目录绑定挂载到宿主机的 Compose 部署可使用：",
            "",
            "```bash",
            'sqlite3 data/xdesk.db ".backup data/xdesk.db.bak"',
            "```",
            "",
            "也可以先停止容器，再备份完整数据目录或命名卷。更多部署说明见 [部署指南](https://github.com/" + repo + "/blob/" + tag + "/docs/deployment.md#升级与数据备份)。",
            "",
        ]
    )
    return "\n".join(lines)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tag", required=True, help="Target git tag (e.g. v1.2.3)")
    parser.add_argument("--repo", default=DEFAULT_REPO, help="GitHub owner/repo")
    parser.add_argument("--output", default="", help="Output markdown file path (stdout if empty)")
    args = parser.parse_args()

    notes = build_notes(args.tag, args.repo)
    if args.output:
        with open(args.output, "w", encoding="utf-8") as f:
            f.write(notes)
    else:
        sys.stdout.write(notes)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
