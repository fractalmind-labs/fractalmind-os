# ci-diagnostician 0.1.0

First version (#161). One duty: find where a failed GitHub Actions check broke.

- Reads through `fractalmind-envd diagnose-ci`, the same code that a bounded Host runs (#155).
- Two trial samples: one that can be located and one without enough evidence. They come from public runs; repository, commits, numbers and paths were replaced.
- No schedule. The Agent works only on a goal it is given.
- Steps that an owner adds from confirmed experience (#172) are written to `ROLE-CHECKS.md` when the Agent is created.

Not tested with a real model yet.
