#!/usr/bin/env python3
"""Check that repository-map.yaml, the README layout and links match the tree.

Runs offline: it checks links to files in this repository, written as relative
paths or as github.com/fractalmind-labs/fractalmind-os URLs on main. Other
addresses are not visited. Links between pages of the documentation site are
checked by its own build.
"""
import re
import subprocess
import sys
from pathlib import Path, PurePosixPath
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[1]
LIFECYCLES = {"active", "maintained", "experimental", "archived"}
# Every directory directly under these is a component that the map must list.
COMPONENT_PARENTS = ("apps", "governance", "protocols", "roms", "runtime", "spec", "workspace")
SKILL_GROUPS = ("coordination", "development", "interfaces", "registry", "validation")
OLD_ORGANIZATION = "github.com/fractalmind-ai"
OLD_ORGANIZATION_PAGE = "docs/site/docs/roadmap/index.md"
REPOSITORY_URL = re.compile(
    r"https://github\.com/fractalmind-labs/fractalmind-os/(?:blob|tree)/main/([^\s)\"'`<>#?|\]]+)"
)
MARKDOWN_LINK = re.compile(r"!?\[(?:[^\[\]]|\[[^\]]*\])*\]\(\s*<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\s*\)")
HTML_LINK = re.compile(r"<(?:a|img)\b[^>]*\b(?:href|src)=\"([^\"]+)\"")
CODE = re.compile(r"^(```|~~~).*?^\1[^\S\n]*$|`[^`\n]*`", re.M | re.S)


def read_map(text):
    """Read the fixed shape of repository-map.yaml without a YAML library."""
    sections, section, entry = {}, None, None
    for line in text.splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        top = re.match(r"(\w+):\s*$", line)
        if top:
            section, entry = sections.setdefault(top[1], []), None
            continue
        item = re.match(r"  (- |  )(\w+): (.*)$", line)
        if item and section is not None:
            if item[1] == "- ":
                entry = {}
                section.append(entry)
            if entry is not None:
                entry[item[2]] = item[3].strip()
    return sections


def check_map(sections, components, exists, readme, text_of):
    problems = []
    listed = {}
    for name in ("repositories", "native_directories"):
        for entry in sections.get(name, []):
            path = entry.get("destination", "")
            if entry.get("status") == "empty-source-repository":
                continue
            if path in listed:
                problems.append(f"repository-map.yaml: {path} is listed twice")
            listed[path] = entry.get("lifecycle")
            if not exists(path):
                problems.append(f"repository-map.yaml: {path} does not exist")
            elif entry.get("lifecycle") not in LIFECYCLES:
                problems.append(f"repository-map.yaml: {path} needs a lifecycle: {', '.join(sorted(LIFECYCLES))}")
            elif entry["lifecycle"] == "archived" and "**Archived.**" not in "\n".join(
                (text_of(f"{path}/README.md") or "").splitlines()[:8]
            ):
                problems.append(f"{path}/README.md: an archived directory must say **Archived.** at the top")
    for path in sorted(components - set(listed)):
        problems.append(f"repository-map.yaml: {path} is missing")
    for path, lifecycle in listed.items():
        if path.startswith("skills/") or path == ".github" or lifecycle not in LIFECYCLES:
            continue
        row = next((line for line in readme.splitlines() if line.startswith(f"| [`{path}`]")), None)
        if row is None:
            problems.append(f"README.md: the layout table does not list {path}")
        elif row.rstrip(" |").rsplit("|", 1)[-1].strip() != lifecycle:
            problems.append(f"README.md: {path} is not marked {lifecycle}, as in repository-map.yaml")
    return problems


def check_links(name, text, exists, markdown):
    """Report links in one file whose target is not in the repository."""
    found = set(REPOSITORY_URL.findall(text))
    problems = [
        f"{name}: {path} is not in this repository"
        for path in sorted(found)
        if not exists(unquote(path).rstrip("/.,;:"))
    ]
    if not markdown:
        return problems
    prose = CODE.sub("", text)
    for target in sorted(set(MARKDOWN_LINK.findall(prose)) | set(HTML_LINK.findall(prose))):
        if re.match(r"[a-z][a-z0-9+.-]*:|#|/|\{", target, re.I):
            continue
        parts = []
        path = PurePosixPath(name).parent / unquote(re.split(r"[#?]", target)[0])
        for part in path.parts:
            if part == ".." and parts and parts[-1] != "..":
                parts.pop()
            elif part != ".":
                parts.append(part)
        if not exists("/".join(parts)):
            problems.append(f"{name}: link to {target} leads nowhere")
    return problems


def linked_files(tracked, sections):
    """Entry points and current documentation; records and nested docs of
    imported projects are left out."""
    readmes = {
        f"{entry.get('destination')}/README.md"
        for name in ("repositories", "native_directories")
        for entry in sections.get(name, [])
    }
    for name in tracked:
        path = PurePosixPath(name)
        if path.suffix in (".ts", ".vue") and name.startswith("docs/site/docs/.vitepress/"):
            yield name, False
        elif path.suffix == ".md" and (
            len(path.parts) == 1
            or name in readmes
            or name in ("skills/README.md", ".github/profile/README.md")
            or (name.startswith("docs/") and not name.startswith(("docs/site/", "docs/product/")))
            or name.startswith("docs/site/docs/")
            or (name.startswith("docs/site/") and len(path.parts) == 3)
        ):
            # Site pages may link without the .md suffix; the build checks those.
            yield name, not name.startswith("docs/site/docs/")


def main():
    tracked = subprocess.check_output(
        ["git", "ls-files", "--cached", "--others", "--exclude-standard"], cwd=ROOT, text=True
    ).splitlines()
    tracked = [name for name in tracked if (ROOT / name).exists()]
    known = set(tracked)
    for name in tracked:
        known.update(str(parent) for parent in PurePosixPath(name).parents)

    def text_of(name):
        return (ROOT / name).read_text(encoding="utf-8") if name in known else None

    components = {
        "/".join(PurePosixPath(name).parts[:2])
        for name in tracked
        if name.split("/")[0] in COMPONENT_PARENTS and name.count("/") >= 2
    } | {
        "/".join(PurePosixPath(name).parts[:3])
        for name in tracked
        if name.startswith(tuple(f"skills/{group}/" for group in SKILL_GROUPS)) and name.count("/") >= 3
    }
    sections = read_map(text_of("repository-map.yaml"))
    problems = check_map(sections, components, known.__contains__, text_of("README.md"), text_of)
    checked = 0
    for name, markdown in linked_files(tracked, sections):
        text = text_of(name)
        problems += check_links(name, text, known.__contains__, markdown)
        if name.startswith("docs/site/") and name != OLD_ORGANIZATION_PAGE and OLD_ORGANIZATION in text:
            problems.append(f"{name}: links to the old fractalmind-ai organization; link here or to the roadmap")
        checked += 1
    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 1
    print(f"Repository map, README layout and links in {checked} files are consistent.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
