# Drives a page over the Chrome DevTools Protocol with nothing but what comes with Python: python3 drive.py ADDRESS PAGE [SCRIPT]
import base64, json, os, socket, struct, sys, time
from urllib.parse import urlparse

at, page = urlparse(sys.argv[1]), sys.argv[2]
s = socket.create_connection((at.hostname, at.port), 10)
s.sendall(f"GET {at.path} HTTP/1.1\r\nHost: {at.netloc}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\n\r\n".encode())
f = s.makefile("rb")
status = f.readline().decode().strip()
while f.readline() not in (b"\r\n", b""):
    pass
if " 101 " not in status + " ":
    sys.exit("not connected: " + status)
count = 0

def call(method, session=None, **params):
    global count
    count += 1
    m = {"id": count, "method": method, "params": params}
    if session:
        m["sessionId"] = session
    data = json.dumps(m).encode()
    s.sendall(struct.pack(">BBQI", 0x81, 0x80 | 127, len(data), 0) + data)
    while True:
        n = f.read(2)[1]
        n = struct.unpack(">H", f.read(2))[0] if n == 126 else struct.unpack(">Q", f.read(8))[0] if n == 127 else n
        got = json.loads(f.read(n))
        if got.get("id") == count:
            if "error" in got:
                sys.exit("refused: " + got["error"]["message"])
            return got["result"]

target = next(t["targetId"] for t in call("Target.getTargets")["targetInfos"] if t["type"] == "page")
session = call("Target.attachToTarget", targetId=target, flatten=True)["sessionId"]
run = lambda script: call("Runtime.evaluate", session, expression=script, awaitPromise=True, returnByValue=True)["result"].get("value")
call("Page.navigate", session, url=page)
for _ in range(100):
    if run("document.readyState") == "complete" and run("location.href") != "about:blank":
        break
    time.sleep(0.05)
print("text:", run("document.body.innerText"))
if len(sys.argv) > 3:
    print("script:", run(sys.argv[3]))
print("picture:", base64.b64decode(call("Page.captureScreenshot", session)["data"])[:4])
