"""Makes docs/demo.gif. Runs the real bm in a pty and draws the frames with pillow.

    python3 -m venv .venv && .venv/bin/pip install pyte pillow
    go build -o /tmp/bmbin/ ./cmd/...
    .venv/bin/python scripts/demo/record.py /tmp/bmbin docs/demo.gif

Only tried on Linux. Needs the DejaVu Sans Mono and Noto Color Emoji fonts.
"""

import fcntl
import os
import pty
import select
import shutil
import struct
import subprocess
import sys
import tempfile
import termios
import time

import pyte
from PIL import Image, ImageDraw, ImageFont

COLS, ROWS = 96, 24
FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"
FONT_BOLD = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf"
EMOJI = "/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf"
SIZE = 15

# Catppuccin Mocha
BG = (30, 30, 46)
FG = (205, 214, 244)
FAINT = (127, 132, 156)
PALETTE = {
    "black": (69, 71, 90), "red": (243, 139, 168), "green": (166, 227, 161),
    "brown": (249, 226, 175), "yellow": (249, 226, 175), "blue": (137, 180, 250),
    "magenta": (203, 166, 247), "cyan": (148, 226, 213), "white": (186, 194, 222),
}
ESC = b"\x1b"


class Screen(pyte.Screen):
    """pyte drops SGR 2 (faint), so remember it as a fake colour."""

    def select_graphic_rendition(self, *attrs, private=False):
        super().select_graphic_rendition(*attrs)
        if 2 in attrs:
            self.cursor.attrs = self.cursor.attrs._replace(fg="faint")


def sh(cmd, cwd, env):
    subprocess.run(cmd, cwd=cwd, env=env, shell=True, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def setup(bindir):
    home = tempfile.mkdtemp(prefix="bm-demo-")
    repo = os.path.join(home, "api")
    os.makedirs(repo)
    fake = os.path.join(home, "fakebin")
    os.makedirs(fake)
    with open(os.path.join(fake, "code"), "w") as f:  # fake VS Code
        f.write("#!/bin/sh\nexit 0\n")
    os.chmod(os.path.join(fake, "code"), 0o755)
    gitconfig = os.path.join(home, ".gitconfig")
    with open(gitconfig, "w") as f:
        f.write("[user]\n\tname = Demo\n\temail = demo@example.com\n[init]\n\tdefaultBranch = main\n")
    env = dict(os.environ, HOME=home, GIT_CONFIG_GLOBAL=gitconfig, GIT_CONFIG_NOSYSTEM="1",
               PATH=f"{fake}:{bindir}:{os.environ['PATH']}", TERM="xterm-256color", LLM="",
               XDG_CONFIG_HOME=os.path.join(home, ".config"))
    for c in [
        "git init -q", "echo v1 > app.py", "git add . && git commit -qm 'Initial commit'",
        "git switch -qc fix/redis-timeout",
        "bm note 'Prod Redis timeout is 30s; batch jobs need longer' >/dev/null",
        "git switch -q main",
        "git switch -qc feature/redis-consumer",
        "echo consumer > consumer.py && git add . && git commit -qm 'Add queue consumer skeleton'",
        "echo client >> consumer.py && git commit -qam 'Wire up the Redis client'",
        "echo fix >> consumer.py",
    ]:
        sh(c, repo, env)
    return home, repo, env


def main():
    bindir, out = sys.argv[1], sys.argv[2]
    home, repo, env = setup(os.path.abspath(bindir))
    env["PS1"] = "\\[\\e[35m\\]~/api\\[\\e[0m\\] \\[\\e[2m\\](feature/redis-consumer)\\[\\e[0m\\] ❯ "

    screen = Screen(COLS, ROWS)
    stream = pyte.ByteStream(screen)
    pid, fd = pty.fork()
    if pid == 0:
        os.chdir(repo)
        os.execvpe("bash", ["bash", "--norc", "--noprofile", "-i"], env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))

    frames = []  # (snapshot, seconds)

    def pump(seconds):
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.02)
            if r:
                try:
                    data = os.read(fd, 65536)
                except OSError:
                    return
                if ESC + b"]11;?" in data:
                    os.write(fd, ESC + b"]11;rgb:1e1e/1e1e/2e2e" + ESC + b"\\")
                if ESC + b"[6n" in data:
                    os.write(fd, ESC + b"[1;1R")
                stream.feed(data)

    def snap(seconds):
        rows = []
        for y in range(ROWS):
            line = screen.buffer[y]
            rows.append([line[x] for x in range(COLS)])
        cursor = (screen.cursor.x, screen.cursor.y, not screen.cursor.hidden)
        frames.append(((rows, cursor), seconds))

    def wait(seconds):
        pump(0.25)
        snap(seconds)

    def type_(text, enter=True):
        for ch in text:
            os.write(fd, ch.encode())
            pump(0.03)
            snap(0.045)
        if enter:
            pump(0.35)
            snap(0.3)
            os.write(fd, b"\r")
            pump(0.6)

    def key(k, hold):
        os.write(fd, {"enter": b"\r", "esc": ESC, "down": ESC + b"[B", "up": ESC + b"[A", "space": b" "}.get(k, k.encode()))
        pump(0.45)
        snap(hold)

    pump(0.8)
    os.write(fd, b"clear\r")
    pump(0.5)
    wait(0.8)
    type_('bm note "Tried Redis streams: ordering broke under load"')
    wait(1.6)
    type_('bm todo "Check the migration rollback"')
    wait(1.2)
    type_('git commit -qam "Fix message ordering in the consumer"')
    wait(1.0)
    type_('LLM=1 bm note "Use advisory locks: SKIP LOCKED starved workers"')
    wait(1.6)
    type_("bm view")
    wait(1.8)
    for ch in "cons":
        key(ch, 0.35)
    wait(1.4)
    key("enter", 2.2)
    key("down", 0.6)
    key("down", 1.0)
    key("space", 1.6)
    key("up", 1.0)
    key("enter", 2.6)
    key("esc", 1.4)
    key("esc", 0.4)
    key("esc", 0.6)
    wait(2.0)
    os.kill(pid, 9)
    render(frames, out)
    shutil.rmtree(home, ignore_errors=True)


def render(frames, out):
    font = ImageFont.truetype(FONT, SIZE)
    bold = ImageFont.truetype(FONT_BOLD, SIZE)
    cw = round(font.getlength("M"))
    ch = SIZE + 5
    pad, bar = 22, 34
    width, height = COLS * cw + pad * 2, ROWS * ch + pad * 2 + bar
    emoji_cache = {}

    def emoji(c):
        if c not in emoji_cache:
            ef = ImageFont.truetype(EMOJI, 109)
            img = Image.new("RGBA", (136, 128), (0, 0, 0, 0))
            ImageDraw.Draw(img).text((0, 0), c, font=ef, embedded_color=True)
            img = img.crop(img.getbbox() or (0, 0, 136, 128))
            emoji_cache[c] = img.resize((ch - 3, ch - 3), Image.LANCZOS)
        return emoji_cache[c]

    def color(name, default):
        if name in ("default", None):
            return default
        if name == "faint":
            return FAINT
        if name.startswith("bright"):
            return PALETTE.get(name[6:], default)
        if name in PALETTE:
            return PALETTE[name]
        if len(name) == 6:
            try:
                return tuple(int(name[i:i + 2], 16) for i in (0, 2, 4))
            except ValueError:
                pass
        return default

    images, durations = [], []
    last = None
    for (rows, cursor), secs in frames:
        key = repr(rows) + repr(cursor)
        if key == last:
            durations[-1] += secs
            continue
        last = key
        img = Image.new("RGB", (width, height), (17, 17, 27))
        d = ImageDraw.Draw(img)
        d.rounded_rectangle((0, 0, width - 1, height - 1), radius=12, fill=BG)
        for i, c in enumerate([(243, 139, 168), (249, 226, 175), (166, 227, 161)]):
            d.ellipse((pad + i * 20, 12, pad + i * 20 + 11, 23), fill=c)
        for y, row in enumerate(rows):
            for x, cell in enumerate(row):
                px, py = pad + x * cw, bar + pad + y * ch
                fg = color(cell.fg, FG)
                bg = color(cell.bg, None)
                if cell.reverse:
                    fg, bg = bg or BG, fg
                if bg:
                    d.rectangle((px, py, px + cw, py + ch), fill=bg)
                c = cell.data
                if not c or c == " ":
                    continue
                if ord(c[0]) >= 0x1F000 or c[0] in "✨":
                    img.paste(emoji(c), (px, py + 1), emoji(c))
                    continue
                d.text((px, py + 2), c, font=bold if cell.bold else font, fill=fg)
                if cell.underscore:
                    d.line((px, py + ch - 3, px + cw, py + ch - 3), fill=fg)
                if cell.strikethrough:
                    d.line((px, py + ch // 2 + 1, px + cw, py + ch // 2 + 1), fill=fg)
        cx, cy, visible = cursor
        if visible:
            px, py = pad + cx * cw, bar + pad + cy * ch
            d.rectangle((px, py + 2, px + cw - 1, py + ch - 1), fill=(166, 173, 200))
        images.append(img)
        durations.append(secs)
    os.makedirs(os.path.dirname(os.path.abspath(out)), exist_ok=True)
    images[0].save(out, save_all=True, append_images=images[1:], duration=[int(s * 1000) for s in durations],
                   loop=0, optimize=True, disposal=1)
    print(f"{out}: {len(images)} frames, {sum(durations):.1f}s")


if __name__ == "__main__":
    main()
