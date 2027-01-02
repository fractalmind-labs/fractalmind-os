import importlib.util
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location(
    "check_repository_docs", Path(__file__).with_name("check-repository-docs.py")
)
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)

MAP = """version: 1
# comment
repositories:
  - source: a
    destination: apps/a
    category: application
    status: imported
    lifecycle: active
    notes: >-
      A note that says lifecycle: nothing.
  - source: b
    destination: apps/b
    lifecycle: archived
  - source: gone
    destination: experimental/gone
    status: empty-source-repository

native_directories:
  - destination: skills/c
    lifecycle: maintained
"""
README = "| [`apps/a`](apps/a) | A | active |\n| [`apps/b`](apps/b) | B | archived |\n"
ARCHIVED = "> **Archived.** Kept for reference.\n"


class RepositoryMap(unittest.TestCase):
    def problems(self, text=MAP, components=("apps/a", "apps/b", "skills/c"), readme=README, note=ARCHIVED):
        return check.check_map(
            check.read_map(text), set(components), {"apps/a", "apps/b", "skills/c"}.__contains__, readme, lambda _: note
        )

    def test_consistent(self):
        self.assertEqual(self.problems(), [])

    def test_each_mismatch_is_reported(self):
        cases = {
            "apps/new is missing": {"components": ("apps/a", "apps/b", "skills/c", "apps/new")},
            "apps/z does not exist": {"text": MAP.replace("apps/a", "apps/z"), "components": ("apps/b", "skills/c")},
            "apps/a needs a lifecycle": {"text": MAP.replace("lifecycle: active", "lifecycle: alive")},
            "listed twice": {"text": MAP.replace("skills/c", "apps/a"), "components": ("apps/a", "apps/b")},
            "must say **Archived.**": {"note": "# B\n"},
            "does not list apps/a": {"readme": README.replace("apps/a", "apps/x")},
            "apps/b is not marked archived": {"readme": README.replace("| archived", "| active")},
        }
        for message, change in cases.items():
            with self.subTest(message):
                self.assertTrue(any(message in p for p in self.problems(**change)), self.problems(**change))


class Links(unittest.TestCase):
    def problems(self, text, name="docs/page.md", markdown=True):
        return check.check_links(name, text, {"README.md", "docs", "docs/a b.md", "apps/a"}.__contains__, markdown)

    def test_valid_links(self):
        self.assertEqual(
            self.problems(
                "[r](../README.md#top) [s](a%20b.md) [x](https://example.com/none) [h](#here) [d](../docs/)\n"
                "https://github.com/fractalmind-labs/fractalmind-os/tree/main/apps/a.\n"
                "`[code](none.md)`\n```\n[code](none.md)\n```\n"
            ),
            [],
        )

    def test_broken_links(self):
        for text in (
            "[r](README.md)",
            "[![badge](https://img.example/x.svg)](LICENSE)",
            '<img src="none.png">',
            "https://github.com/fractalmind-labs/fractalmind-os/blob/main/apps/none.md",
            "[out](../../outside.md)",
        ):
            with self.subTest(text):
                self.assertEqual(len(self.problems(text)), 1)

    def test_source_files_are_checked_for_repository_urls_only(self):
        self.assertEqual(self.problems("[r](none.md)", "site.ts", markdown=False), [])
        url = "https://github.com/fractalmind-labs/fractalmind-os/tree/main/none"
        self.assertEqual(len(self.problems(f"href: '{url}'", "site.ts", markdown=False)), 1)


if __name__ == "__main__":
    unittest.main()
