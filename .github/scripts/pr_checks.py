import json
import os
import re
import sys

HEADINGS = ("Why", "What changed", "Scope", "Tradeoffs", "Evidence", "Merge danger")
REQUIRED = ("Scope", "Evidence")
REVIEW_LABEL = "review-passed"
BODY_EXEMPT_AUTHORS = ("dependabot[bot]",)
RISKY_LIST = ".github/risky-paths.txt"
PR_TEMPLATE = ".github/pull_request_template.md"
DOC_PATHS = ("docs/**/*.md", "*.md", "**/README.md")
SHIPPED_PATHS = ("cmd/pluxy/newpackage/**", "coding-tools/*/pages/**")
FOOTER = "<!-- codesmith:footer -->"
COMMENT = re.compile(r"<!--.*?-->", re.S)
CODE = re.compile(r"^ {0,3}(```|~~~).*?^ {0,3}\1[^\n]*$|`[^`\n]*`", re.S | re.M)
HEADING = re.compile(r"^## (.+?)\s*$")
FENCE = re.compile(r"^ {0,3}(```|~~~)")
EMPTY_ANSWERS = {"", "n/a", "na", "none", "nothing", "tbd", "todo"}
PLACEHOLDER = re.compile(
    r"\b(?:tbd|tba|todo|wip|placeholder)\b"
    r"|\bcoming soon\b"
    r"|\b(?:to|will) follow\b"
    r"|\b(?:will|to|shall) be (?:added|posted|attached|updated|included|provided|filled(?: in)?|linked|pasted)\b"
    r"|\bwill (?:add|post|attach|paste|link) (?:it|them|the|this|that|evidence|results?|output|logs?|runs?)\b"
    r"|\b(?:added|posted|attached|filled in|updated) (?:later|soon|once|after|when)\b",
    re.I,
)


def split_sections(body):
    text = body.replace("\r\n", "\n").split(FOOTER)[0]
    text = COMMENT.sub("", text)
    before = []
    sections = []
    fenced = False
    for line in text.split("\n"):
        if FENCE.match(line):
            fenced = not fenced
        match = None if fenced else HEADING.match(line)
        if match:
            sections.append((match.group(1), []))
        elif sections:
            sections[-1][1].append(line)
        else:
            before.append(line)
    return "\n".join(before), [(title, "\n".join(lines).strip()) for title, lines in sections]


def body_problems(body):
    before, sections = split_sections(body)
    titles = [title for title, _ in sections]
    problems = []
    if before.strip():
        problems.append("text before the first '## ' heading: the body starts with the first section")
    last = -1
    for title in titles:
        if title not in HEADINGS:
            problems.append(f"unknown heading '## {title}' (headings: {', '.join(HEADINGS)})")
        elif HEADINGS.index(title) <= last:
            problems.append(f"heading '## {title}' is out of order or repeated (order: {', '.join(HEADINGS)})")
        else:
            last = HEADINGS.index(title)
    for name in REQUIRED:
        if name not in titles:
            problems.append(f"missing '## {name}'")
    for title, content in sections:
        if title in HEADINGS and not content:
            problems.append(f"'## {title}' is empty")
    for title, content in sections:
        if title != "Evidence" or not content:
            continue
        if content.strip(" .-*_`").lower() in EMPTY_ANSWERS:
            problems.append(f"'## Evidence' says nothing: '{content}'")
        else:
            found = PLACEHOLDER.search(CODE.sub(" ", content))
            if found:
                problems.append(
                    f"'## Evidence' promises evidence instead of showing it ('{found.group(0)}'): "
                    "run the checks first, then put the commands and their output in the body"
                )
    return problems


def glob_regex(pattern):
    out = []
    i = 0
    while i < len(pattern):
        if pattern.startswith("**/", i):
            out.append("(?:.*/)?")
            i += 3
        elif pattern.startswith("**", i):
            out.append(".*")
            i += 2
        elif pattern[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pattern[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pattern[i]))
            i += 1
    return re.compile("".join(out) + r"\Z")


def matches(path, patterns):
    return any(glob_regex(p).match(path) for p in patterns)


def read_patterns(text):
    include, exclude = [], []
    for line in text.splitlines():
        line = line.strip()
        if line.startswith("!"):
            exclude.append(line[1:])
        elif line:
            include.append(line)
    return include, exclude


def is_doc(path):
    if path.startswith("."):
        return path == PR_TEMPLATE
    return matches(path, DOC_PATHS) and not matches(path, SHIPPED_PATHS)


def docs_only(files):
    return bool(files) and all(is_doc(path) for path in files)


def risky_files(files, list_text):
    include, exclude = read_patterns(list_text)
    return [f for f in files if matches(f, include) and not matches(f, exclude)]


def stale_patterns(list_text, tracked):
    include, _ = read_patterns(list_text)
    return [p for p in include if not any(glob_regex(p).match(t) for t in tracked)]


def review_problems(files, labels, list_text):
    hits = risky_files(files, list_text)
    if not hits or REVIEW_LABEL in labels:
        return []
    lines = [f"this PR changes files on the risky-path list ({RISKY_LIST}) and has no review recorded:"]
    lines += [f"  {f}" for f in hits]
    lines.append(
        f"Have a reviewer who neither wrote nor fixed the change post a review of it on this PR, "
        f"fix or answer its findings, then add the '{REVIEW_LABEL}' label. The check runs again when the label is added."
    )
    return lines


def read_nul(path):
    with open(path, "rb") as f:
        return [p.decode() for p in f.read().split(b"\0") if p]


def main(argv):
    command = argv[1]
    if command == "body":
        files = read_nul(argv[2])
        if docs_only(files):
            print("docs-only change: the PR body is not checked")
            return 0
        author = os.environ.get("PR_AUTHOR") or ""
        if author in BODY_EXEMPT_AUTHORS:
            print(f"PR by {author}: the PR body is not checked, its CI is its evidence")
            return 0
        problems = body_problems(os.environ.get("PR_BODY") or "")
        for problem in problems:
            print(f"PR body: {problem}")
        if problems:
            print("The sections are in .github/pull_request_template.md; edit the PR body to fix this.")
        return 1 if problems else 0
    if command == "review":
        files = read_nul(argv[2])
        labels = json.loads(os.environ.get("PR_LABELS") or "[]")
        with open(RISKY_LIST) as f:
            lines = review_problems(files, labels, f.read())
        for line in lines:
            print(line)
        return 1 if lines else 0
    print(f"unknown command {command!r}")
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
