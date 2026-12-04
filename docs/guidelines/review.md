# Review process

Every task in a plan goes through independent review before the next task starts.

## The loop

1. **Implement** the task, test first, following `docs/guidelines/go.md` and/or `docs/guidelines/react.md`.
2. **Check:** `make lint` and `make test` both pass. Don't send a task for review with failing checks.
3. **Review:** a fresh `feature-dev:code-reviewer` agent (one that didn't write the code) reads the diff for the task, the task in the plan, the design, and the guidelines. It reports findings, each with a file and line, what's wrong, and why it matters. 
4. **Fix** every finding, or reply with a reason why it shouldn't be changed. Run the checks again.
5. **Re-review** with a *new* fresh `feature-dev:code-reviewer` agent, looking at the updated diff and the previous findings.
6. **Repeat** until a review comes back with **no findings**. Then commit and move to the next task.

## What reviewers check

- **Correctness:** does it do what the plan and design say, including edge cases?
- **Tests:** is every behavior tested, are the tests meaningful (they'd fail if the code broke), and is coverage at or above the target?
- **Guidelines:** layout, naming, errors, security, accessibility (React), per the guideline files.
- **Readability:** would someone new to the project understand it without asking?
- **Scope:** nothing built that the task didn't ask for.

Reviewers judge against the guidelines and the plan, not personal taste. A preference that isn't in the guidelines is a suggestion, not a finding. If a suggestion keeps coming up, it's a sign the guidelines need a new rule: propose it to the user.

## Stopping a stuck loop

If a task is still getting findings after **3 review rounds**, stop and bring the open findings to the user instead of looping again. It usually means the plan or the guidelines are unclear, and that's the user's call.

## After the last task

Run `/code-review high` on the whole stage's diff (from the commit before the stage's first task), to hunt for bugs that only show across tasks. Fix the findings and run it again, with the same stop rule: no findings means done, and after 3 rounds bring what's left to the user.
