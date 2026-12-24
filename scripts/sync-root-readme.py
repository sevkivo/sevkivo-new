#!/usr/bin/env python3
"""Build the repository root README from each component README.md file."""

from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "README.txt"
EXCLUDED = {".git", "node_modules", "dist", "build", "coverage"}


def component_readmes() -> list[Path]:
    files = []
    for path in ROOT.iterdir():
        if not path.is_dir() or path.name in EXCLUDED or path.name.startswith("."):
            continue
        readme = path / "README.md"
        if readme.is_file():
            files.append(readme)
    return sorted(files, key=lambda p: p.parent.name.lower())


def build() -> str:
    readmes = component_readmes()
    sections = [
        "# Sevkivo Project — Component Documentation",
        "",
        "Bu dosya alt projelerin README.md dosyalarından otomatik üretilir.",
        "Elle düzenlemeyin; güncellemek için `python3 scripts/sync-root-readme.py` çalıştırın.",
        "",
        f"Son senkronizasyonda {len(readmes)} bileşen bulundu.",
        "",
        "## Bileşenler",
        "",
    ]

    for readme in readmes:
        relative = readme.parent.relative_to(ROOT).as_posix()
        content = readme.read_text(encoding="utf-8").strip()
        sections.extend(
            [
                f"## {relative}",
                "",
                f"Kaynak: `{relative}/README.md`",
                "",
                content,
                "",
                "---",
                "",
            ]
        )

    return "\n".join(sections).rstrip() + "\n"


def main() -> None:
    OUTPUT.write_text(build(), encoding="utf-8")
    print(f"Updated {OUTPUT.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
