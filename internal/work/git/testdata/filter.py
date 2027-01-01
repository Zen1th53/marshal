"""A Git filter-process v2 for small test files."""
import sys

source = sys.stdin.buffer
sink = sys.stdout.buffer


def packets():
    while header := source.read(4):
        size = int(header, 16)
        if not size:
            return
        yield source.read(size - 4)


def send(*values):
    for value in values:
        sink.write(b"%04x" % (len(value) + 4) + value)
    sink.write(b"0000")
    sink.flush()


greeting = list(packets())
assert greeting == [b"git-filter-client\n", b"version=2\n"]
send(b"git-filter-server\n", b"version=2\n")
list(packets())
send(b"capability=clean\n", b"capability=smudge\n")
while request := list(packets()):
    data = b"".join(packets())
    send(b"status=success\n")
    send(data.upper() if b"command=clean\n" in request else data.lower())
    send()
