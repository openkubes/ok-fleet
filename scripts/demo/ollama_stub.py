"""Loopback-only Ollama stub for the README demo: a simulated, deterministic answer."""
import json
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


# ----- Ollama stub (loopback, simulated answer) -----

class OllamaStub(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), _OllamaHandler)
        self.bundles = []


class _OllamaHandler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))))
        assert self.path == "/api/chat", self.path
        bundle = json.loads(body["messages"][-1]["content"])
        self.server.bundles.append(bundle)
        time.sleep(1.2)  # visible "asking" state
        data = json.dumps({"model": body.get("model"), "done": True,
                           "message": {"role": "assistant", "content": answer(bundle)}}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def answer(bundle):
    """A deterministic, simulated explanation that cites only the bundle's own IDs."""
    f = bundle["findings"][0]
    ev = f["evidence"][:3]
    observed = "\n".join(f"- {e['subject']}: {e['key']} = {e['value']} [{e['id']}]" for e in ev)
    cite = ", ".join(f"[{e['id']}]" for e in ev[:2])
    return (f"## Observed\n{observed}\n\n"
            f"## Likely causes\n"
            f"- The {f['rule']} finding [{f['id']}] may come from a recent change to {f['subject']}; "
            f"the evidence {cite} is consistent with that, but does not prove it.\n"
            f"- Coverage gaps, if any, could hide a related cause.\n\n"
            f"## Read-only checks\n"
            f"- Compare the current state with the last known good revision.\n"
            f"- Review recent events for the affected objects.\n"
            f"- Confirm the dependent services' readiness.")
