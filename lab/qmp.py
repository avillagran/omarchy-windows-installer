"""Drive the lab VM: qmp.py SOCKET shot OUT.png | click X Y | key KEY... | type TEXT | quit"""
import json, socket, sys, time

sock = socket.socket(socket.AF_UNIX)
sock.connect(sys.argv[1])
stream = sock.makefile("rw")
stream.readline()


def run(command, **arguments):
    stream.write(json.dumps({"execute": command, "arguments": arguments}) + "\n")
    stream.flush()
    while True:
        reply = json.loads(stream.readline())
        if "return" in reply:
            return reply["return"]
        if "error" in reply:
            sys.exit(reply["error"]["desc"])


def press(*names):
    run("send-key", keys=[{"type": "qcode", "data": name} for name in names])
    time.sleep(0.08)


run("qmp_capabilities")
action, rest = sys.argv[2], sys.argv[3:]
if action == "shot":
    run("screendump", filename=rest[0], format="png")
elif action == "click":  # pixels of the 1280x800 screen
    axes = zip("xy", map(int, rest), (1280, 800))
    run("input-send-event", events=[{"type": "abs", "data": {"axis": a, "value": v * 32767 // size}} for a, v, size in axes])
    for down in True, False:
        time.sleep(0.2)
        run("input-send-event", events=[{"type": "btn", "data": {"down": down, "button": "left"}}])
elif action == "key":
    for chord in rest:
        press(*chord.split("+"))
elif action == "type":
    names = {" ": ["spc"], "-": ["minus"], ".": ["dot"], "/": ["slash"], "|": ["shift", "backslash"], "\n": ["ret"],
             "_": ["shift", "minus"], "*": ["shift", "8"], ";": ["semicolon"], "=": ["equal"], ",": ["comma"],
             ">": ["shift", "dot"], "&": ["shift", "7"], "'": ["apostrophe"], '"': ["shift", "apostrophe"], "$": ["shift", "4"],
             ":": ["shift", "semicolon"], "{": ["shift", "bracket_left"], "}": ["shift", "bracket_right"],
             "[": ["bracket_left"], "]": ["bracket_right"]}
    for char in rest[0]:
        press(*names.get(char, ["shift", char.lower()] if char.isupper() else [char]))
elif action == "quit":
    run("quit")
