# /// script
# requires-python = ">=3.11"
# dependencies = ["pyte==0.8.2", "wcwidth==0.9.6"]
# ///
"""Records docs/demo/demo.svg, the terminal recording in the README.

    uv run docs/demo/record.py

It builds depflow from this checkout, runs `depflow plan` and `depflow execute --edit` in a
pseudo-terminal, and edits the plan by typing into a real vi. fake_gh.py stands in for gh, so nothing
reaches GitHub. depflow runs with its default settings and really waits for the made-up CI, so
recording takes about six minutes; the SVG cuts the waits short. Status lines keep the color depflow
gives them, and the SVG colors the rest.

It needs uv, Go and vi, all of which the devcontainer has.
"""

import fcntl
import html
import os
import pty
import re
import select
import struct
import subprocess
import sys
import tempfile
import termios
from pathlib import Path
from typing import NamedTuple

import pyte
from wcwidth import wcswidth

HERE = Path(__file__).resolve().parent
COLUMNS, ROWS = 104, 20

# A bare vi: no status line, and none of the terminal queries that Vim adds for xterm.
VIMRC = """\
set nocompatible noswapfile nobackup nowrap noshowcmd noruler laststatus=0 shortmess+=IF
set t_RV= t_u7= t_TI= t_TE= t_RB= t_RF=
"""


class Line(NamedTuple):
    """One line of the terminal. Its color is that of its first character, as a status line has only one."""

    text: str
    color: str = "default"


class Frame(NamedTuple):
    """One picture of the recording. Only the editor shows a cursor, as a row and a column."""

    seconds: float
    lines: list[Line]
    cursor: tuple[int, int] | None = None


class Screen(pyte.Screen):
    """A terminal screen that ignores Vim's private key-mode codes, which pyte takes for colors."""

    def select_graphic_rendition(self, *attributes, private=False):
        if not private:
            super().select_graphic_rendition(*attributes)


class Session:
    """A command running in a pseudo-terminal, and each distinct screen it has shown."""

    def __init__(self, env, *command):
        self.frames = []
        self.editing = False
        self.screen = Screen(COLUMNS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        self.process, self.terminal = pty.fork()
        if self.process == 0:
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLUMNS, 0, 0))
            os.execvpe(command[0], command, env)

    def lines(self):
        lines = [Line(text.rstrip(), self.screen.buffer[row][0].fg) for row, text in enumerate(self.screen.display)]
        while len(lines) > 1 and not lines[-1].text:
            lines.pop()
        return lines

    def text(self):
        return [line.text for line in self.lines()]

    def keep(self, seconds=None):
        """Adds the screen to the frames, unless it is the one added last."""
        lines = self.lines()
        if seconds is None:
            seconds = 0.5 if lines[-1].text.startswith("  Waiting") else 0.2
        cursor = (self.screen.cursor.y, self.screen.cursor.x) if self.editing else None
        if any(line.text for line in lines) and (not self.frames or self.frames[-1][1:] != (lines, cursor)):
            self.frames.append(Frame(seconds, lines, cursor))

    def read(self, quiet):
        """Reads output until there has been none for quiet seconds. Returns False once the command has ended."""
        while select.select([self.terminal], [], [], quiet)[0]:
            try:
                output = os.read(self.terminal, 65536)
            except OSError:  # how Linux reports that the command has closed the terminal
                output = b""
            if not output:
                return False
            # The editor opens and closes the alternate screen; a progress redraw moves the cursor up.
            for part in re.split(rb"(\x1b\[\?1049[hl])|(?=\x1b\[\d*A)", output):
                if not part:
                    continue
                if part.startswith(b"\x1b[?1049"):
                    self.editing = part.endswith(b"h")
                    self.screen.reset()
                    continue
                if not self.editing and re.match(rb"\x1b\[\d*A", part):
                    self.keep()
                self.stream.feed(part)
        return True

    def press(self, keys, seconds):
        """Types keys into the editor and shows the result for so many seconds."""
        os.write(self.terminal, keys.encode())
        self.read(0.3)
        self.keep(seconds)

    def go_to(self, text, seconds):
        line = next(number for number, line in enumerate(self.text(), 1) if text in line)
        self.press(f"{line}G", seconds)

    def finish(self, seconds):
        """Returns the frames of the whole command, the last one shown for so many seconds."""
        while self.read(1):
            self.keep()
        self.keep()
        self.frames[-1] = self.frames[-1]._replace(seconds=seconds)
        _, status = os.waitpid(self.process, 0)
        if code := os.waitstatus_to_exitcode(status):
            sys.exit("\n".join([*self.text(), f"depflow failed with exit code {code}"]))
        return self.frames


def record(scratch):
    """Returns the frames of both commands, each typed at a prompt first."""
    env = {
        # Nothing else is passed on, so that nobody's own depflow or editor settings show up.
        "PATH": f"{scratch}:{os.environ['PATH']}",
        "HOME": str(scratch),
        "TMPDIR": str(scratch),
        "TERM": "xterm-256color",
        "LANG": "C.UTF-8",
        "EDITOR": f"vi -u {scratch}/vimrc -i NONE",
        "FAKE_GH_STATE": f"{scratch}/state.json",
    }
    subprocess.run(["go", "build", "-o", scratch / "depflow", "."], cwd=HERE.parents[1], check=True)
    (scratch / "gh").write_text(f'#!/bin/sh\nexec "{sys.executable}" "{HERE}/fake_gh.py" "$@"\n')
    (scratch / "gh").chmod(0o755)
    (scratch / "vimrc").write_text(VIMRC)

    plan = Session(env, "depflow", "plan")
    frames = at_prompt("depflow plan", plan.finish(seconds=4.6)[-1:])

    execute = Session(env, "depflow", "execute", "--edit")
    while not execute.editing:
        if not execute.read(0.3):
            sys.exit("\n".join(["depflow ended without opening the editor:", *execute.text()]))
    execute.read(1)
    execute.keep(2.4)
    execute.go_to("#209", 0.7)  # move the security update to the top
    execute.press("dd", 0.6)
    execute.go_to("#212", 0.4)
    execute.press("P", 1.3)
    execute.go_to("#203", 0.7)  # and leave one PR out
    execute.press("cw", 0.3)
    for letter in "skip":
        execute.press(letter, 0.12)
    execute.press("\x1b", 1.2)
    for letter in ":wq":
        execute.press(letter, 0.25)
    os.write(execute.terminal, b"\r")
    return frames + at_prompt("depflow execute --edit", execute.finish(seconds=5.5))


def at_prompt(command, frames):
    """Puts the prompt and the typed command before frames, and above all but the editor's."""
    typed = [Frame(0.05, [Line(f"$ {command[:end]}")]) for end in range(len(command) + 1)]
    typed[0] = typed[0]._replace(seconds=0.5)
    typed[-1] = typed[-1]._replace(seconds=0.35)
    return typed + [
        frame if frame.cursor else frame._replace(lines=[Line(f"$ {command}"), *frame.lines]) for frame in frames
    ]


CELL, LINE, MARGIN, TITLE_BAR = 8, 18.5, 18, 40

STYLE = """\
text{font:13.2px ui-monospace,SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace;fill:#c9d1d9;white-space:pre}
.prompt{fill:#3fb950}.command{fill:#79c0ff;font-weight:600}.heading{fill:#f0f6fc;font-weight:600}
.pick{fill:#3fb950;font-weight:600}.skip{fill:#d29922;font-weight:600}.dim{fill:#7d8590}.alert{fill:#ff7b72}
.red{fill:#ff7b72}.green{fill:#3fb950}.brown{fill:#d29922}.blue{fill:#58a6ff}
.row{fill:#1f2937}.cursor{fill:#8b949e;opacity:.75}"""


def color(line, editor):
    """Returns the SVG markup for one line of the terminal. The colors go by pyte's names: its brown is yellow."""

    def span(name, text):
        return f'<tspan class="{name}">{html.escape(text, quote=False)}</tspan>' if text else ""

    text = line.text
    if line.color != "default" and not editor:
        return span(line.color, text)
    if text.startswith("$ "):
        return span("prompt", "$ ") + span("command", text[2:])
    if editor and (found := re.match(r"(pick|skip)(.*?)(# security: \w+)?$", text)):
        action, rest, alert = found.groups(default="")
        details = span("dim", rest) if action == "skip" else html.escape(rest, quote=False)
        return span(action, action) + details + span("alert", alert)
    if editor and text.startswith(("#", "~")):
        return span("dim", text)
    if re.match(r"ORDER |Planned order|Excluded by", text):
        return span("heading", text)
    return html.escape(text, quote=False)


def render(frames):
    """Returns an SVG that shows frames in turn: a film strip of them all, moved one step at a time."""
    rows = max(len(frame.lines) for frame in frames)
    width, height = COLUMNS * CELL, rows * LINE + 8
    total = sum(frame.seconds for frame in frames)
    texts, strip, steps, start = {}, [], [], 0
    for index, frame in enumerate(frames):
        top = index * height
        steps.append(f"{100 * start / total:.3f}%{{transform:translateY({-top:g}px)}}")
        start += frame.seconds
        if frame.cursor:
            row, column = frame.cursor
            if row < ROWS - 1:  # the last row is vi's command line
                strip.append(
                    f'<rect class="row" x="-8" y="{top + row * LINE + 1:g}" width="{width + 16}" height="{LINE}"/>'
                )
            strip.append(
                f'<rect class="cursor" x="{column * CELL}" y="{top + row * LINE + 2:g}" width="{CELL}" height="{LINE - 2}"/>'
            )
        for row, line in enumerate(frame.lines, 1):
            if line.text:
                # Most lines stay for many frames, so each distinct line is drawn once and reused.
                text = f'textLength="{wcswidth(line.text) * CELL}">{color(line, editor=bool(frame.cursor))}</text>'
                name = texts.setdefault(text, f"t{len(texts)}")
                strip.append(f'<use href="#{name}" y="{top + row * LINE - 4:g}"/>')
    # Without animation, the last frame is the one to see: the finished run.
    last = f"transform:translateY({-(len(frames) - 1) * height:g}px)"
    definitions = "".join(f'<text id="{name}" {text}' for text, name in texts.items())
    outer_width, outer_height = width + 2 * MARGIN, TITLE_BAR + height + 10
    return f"""\
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {outer_width} {outer_height:g}" role="img" aria-label="Terminal recording of depflow plan and depflow execute --edit, with the waits cut short">
<style>
{STYLE}
.strip{{{last};animation:play {total:.2f}s steps(1,end) infinite}}
@keyframes play{{{"".join(steps)}100%{{{last}}}}}
@media(prefers-reduced-motion:reduce){{.strip{{animation:none}}}}
</style>
<defs>{definitions}</defs>
<rect x=".5" y=".5" width="{outer_width - 1}" height="{outer_height - 1:g}" rx="9.5" fill="#0d1117" stroke="#30363d"/>
<circle cx="22" cy="20" r="6" fill="#ff5f57"/><circle cx="42" cy="20" r="6" fill="#febc2e"/><circle cx="62" cy="20" r="6" fill="#28c840"/>
<text class="dim" x="50%" y="24.5" text-anchor="middle">acme/storefront (waits cut short)</text>
<svg x="{MARGIN}" y="{TITLE_BAR}" width="{width}" height="{height:g}"><g class="strip">{"".join(strip)}</g></svg>
</svg>
"""


def main():
    print("Recording. depflow really waits for the made-up CI, so this takes about six minutes.", flush=True)
    with tempfile.TemporaryDirectory() as scratch:
        frames = record(Path(scratch))
    svg = render(frames)
    (HERE / "demo.svg").write_text(svg, encoding="utf-8")
    seconds = sum(frame.seconds for frame in frames)
    print(f"Wrote {HERE / 'demo.svg'}: {len(frames)} frames, {seconds:.0f} seconds, {len(svg) / 1024:.0f} KB.")


if __name__ == "__main__":
    main()
