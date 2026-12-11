"""Stands in for gh while record.py records the README demo.

It answers the calls depflow makes with made-up pull requests and keeps the run's progress in the
JSON file $FAKE_GH_STATE. It fails on any other call, so when depflow starts to call gh differently,
recording stops instead of showing something depflow no longer does.
"""

import json
import os
import re
import shlex
import sys
import time
from pathlib import Path

URL = "https://github.com/acme/storefront"

# number: (title, branch, dependency type)
PULL_REQUESTS = {
    198: ("fix(deps): bump react from 18.3.1 to 19.2.1", "npm_and_yarn/react-19.2.1", "direct:production"),
    203: ("fix(deps): bump express from 5.1.0 to 5.2.1", "npm_and_yarn/express-5.2.1", "direct:production"),
    208: ("chore(deps-dev): bump eslint from 9.39.1 to 9.39.2", "npm_and_yarn/eslint-9.39.2", "direct:development"),
    209: ("fix(deps): bump axios from 1.11.0 to 1.12.0", "npm_and_yarn/axios-1.12.0", "direct:production"),
    212: (
        "ci(actions): bump actions/checkout from 7.0.0 to 7.0.1",
        "github_actions/actions/checkout-7.0.1",
        "direct:production",
    ),
    215: ("fix(deps): bump zod from 4.1.12 to 4.1.13", "npm_and_yarn/zod-4.1.13", "direct:production"),
}
ALERT = {"ecosystem": "npm", "package": "axios", "severity": "high"}
MERGE_CAPABILITIES = {"url": URL, "mergeCommitAllowed": True, "squashMergeAllowed": True, "rebaseMergeAllowed": True}

# How long one call takes: about as long as a real one, so that every step of a run is on screen.
CALL_SECONDS = 0.3
# How long a Dependabot rebase or a CI run takes: less than depflow's default poll interval, so each
# wait lasts one poll.
JOB_SECONDS = 20


class Repository:
    """The made-up repository, as the calls made so far have left it."""

    def __init__(self, merged=(), rebased=None, jobs=None):
        self.merged = list(merged)  # PR numbers, in merge order
        self.rebased = dict(rebased or {})  # PR number: how many merges its branch contains
        self.jobs = dict(jobs or {})  # job: when it started

    def start(self, job):
        self.jobs.setdefault(job, time.time())

    def finished(self, job):
        """Reports whether job is done, starting it when it has not started yet."""
        self.start(job)
        return time.time() - self.jobs[job] >= JOB_SECONDS

    def merge_commit(self, number):
        return f"{self.merged.index(number) + 1:040x}" if number in self.merged else ""

    def head(self, number):
        return f"{number:020x}{self.rebased.get(str(number), 0):020x}"

    def behind_by(self, number):
        rebase = f"rebase {number} onto {len(self.merged)}"
        if rebase in self.jobs and self.finished(rebase):
            self.rebased[str(number)] = len(self.merged)
        return len(self.merged) - self.rebased.get(str(number), 0)


def check(name, done):
    if done:
        return {"name": name, "status": "COMPLETED", "conclusion": "SUCCESS"}
    return {"name": name, "status": "IN_PROGRESS", "conclusion": ""}


def first_commit(number):
    title, _, dependency_type = PULL_REQUESTS[number]
    dependency = re.search(r"bump (\S+) from", title)[1]
    metadata = f"updated-dependencies:\n- dependency-name: {dependency}\n  dependency-type: {dependency_type}\n"
    return {"commits": {"nodes": [{"commit": {"message": f"{title}\n\n---\n{metadata}...\n"}}]}}


def answer(repository, args):
    """Returns what gh prints for args, or None when it prints nothing."""
    match args:
        case ["pr", "list", *_]:
            return [
                {
                    "number": number,
                    "title": title,
                    "body": "",
                    "url": f"{URL}/pull/{number}",
                    "isDraft": False,
                    "author": {"login": "app/dependabot"},
                    "labels": [{"name": "dependencies"}],
                    "headRefName": f"dependabot/{branch}",
                    "baseRefName": "main",
                }
                for number, (title, branch, _) in PULL_REQUESTS.items()
                if number not in repository.merged
            ]
        case ["pr", "view", number, *_]:
            number = int(number)
            title, branch, _ = PULL_REQUESTS[number]
            head = repository.head(number)
            done = repository.finished(f"checks on {head}")
            return {
                "number": number,
                "title": title,
                "state": "MERGED" if number in repository.merged else "OPEN",
                "mergeable": "MERGEABLE",
                "mergeCommit": {"oid": repository.merge_commit(number)},
                "headRefName": f"dependabot/{branch}",
                "headRefOid": head,
                "baseRefName": "main",
                "statusCheckRollup": [check("test", done), check("lint", done)],
            }
        case ["pr", "review", *_]:
            return None
        case ["pr", "merge", number, *_]:
            repository.merged.append(int(number))
            return None
        case ["repo", "view", *_]:
            return MERGE_CAPABILITIES
        case ["run", "list", *_]:
            commit = repository.merge_commit(repository.merged[-1])
            done = repository.finished(f"post-merge CI on {commit}")
            run = {"name": "CI", "headSha": commit, "event": "push", "startedAt": ""}
            return [run | {"status": "completed" if done else "in_progress", "conclusion": "success" if done else ""}]
        case ["api", "graphql", *rest] if numbers := re.findall(r"pr(\d+): pullRequest", " ".join(rest)):
            return {"data": {"repository": {f"pr{number}": first_commit(int(number)) for number in numbers}}}
        case ["api", "graphql", *_]:
            return {"data": {"repository": MERGE_CAPABILITIES | {"pullRequest": {"isMergeQueueEnabled": False}}}}
        case ["api", path, *_] if "/dependabot/alerts" in path:
            return ALERT
        case ["api", path, *_] if "/compare/" in path:
            number = next(number for number, (_, branch, _) in PULL_REQUESTS.items() if branch.split("/")[-1] in path)
            return {"behind_by": repository.behind_by(number)}
        case ["api", path, *_] if found := re.search(r"/issues/(\d+)/comments$", path):
            repository.start(f"rebase {found[1]} onto {len(repository.merged)}")
            return {"id": int(found[1])}
        case ["api", path, *_] if "/reactions" in path:
            return [{"content": "+1", "user": "dependabot[bot]"}]
        case _:
            sys.exit(f"fake gh: unexpected call: gh {shlex.join(args)}")


def main():
    time.sleep(CALL_SECONDS)
    state = Path(os.environ["FAKE_GH_STATE"])
    repository = Repository(**json.loads(state.read_text())) if state.exists() else Repository()
    output = answer(repository, sys.argv[1:])
    state.write_text(json.dumps(vars(repository)))
    if output is not None:
        print(json.dumps(output))


if __name__ == "__main__":
    main()
