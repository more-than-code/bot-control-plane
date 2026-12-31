#!/usr/bin/env python3
"""Runs relay-setup.sh from an interactive shell in a terminal of its own, as
Cloud Shell does, and pastes something into its first question.

paste.py <folder> <script> <command> <piece in hex>...

A second's pause less a bit stands between the pieces. "ran" in the text of a
piece becomes the name of a file in the folder: when that file is there at the
end, the shell has run a part of the paste. The last line is what happened."""
import os, pty, re, select, sys, time

folder, script, command, *pieces = sys.argv[1:]
seen = b""


def look(seconds, until=None):
    """Reads the screen until the text is there, or for the whole time."""
    global seen
    end = time.time() + seconds
    while (left := end - time.time()) > 0:
        if until and re.search(until, seen):
            return True
        if select.select([fd], [], [], left)[0]:
            try:
                seen += os.read(fd, 65536)
            except OSError:
                break
    return bool(until and re.search(until, seen))


def send(data):
    global seen
    while data:
        ready = select.select([fd], [fd], [], 10)
        if ready[0]:
            seen += os.read(fd, 65536)
        if ready[1]:
            data = data[os.write(fd, data[:1024]):]
        if not any(ready):
            sys.exit("the terminal takes nothing more")


def need(ok, text):
    if not ok:
        print(seen[-3000:].decode(errors="replace"))
        sys.exit(text)


child, fd = pty.fork()
if child == 0:
    os.chdir(folder)
    os.environ.update(PS1="ready> ", HISTFILE="", TERM="xterm")
    os.execvp("bash", ["bash", "--norc", "--noprofile", "-i"])
need(look(20, rb"ready> "), "no shell")
send(f"bash {script} {command}; echo ended=$?\n".encode())
need(look(60, rb"\r\n> "), "no question")
for i, piece in enumerate(pieces):
    if i:
        look(0.7)
    send(bytes.fromhex(piece))
if not look(3, rb"ended=\d"):
    send(b"\x03")
need(look(20, rb"ended=\d"), "Ctrl-C did not end it")
ended = re.search(rb"ended=(\d+)", seen)[1].decode()
look(0.5)
seen = b""
# The shell has its terminal again, as it was.
send(b"stty -a; echo still=$((40+2))\n")
need(look(20, rb"still=42\r\n"), "the shell is gone")
modes = seen.decode(errors="replace").split()
need(all(m in modes for m in ("isig", "icanon", "echo", "iexten")), "the terminal is not as it was")
print("RAN" if os.path.exists(os.path.join(folder, "ran")) else "safe", ended)
