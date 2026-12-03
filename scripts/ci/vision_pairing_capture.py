import argparse
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import subprocess


PHASES = {"pairing", "paired", "restart-reconnected", "cold-reconnected"}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("device")
    parser.add_argument("output", type=Path)
    args = parser.parse_args()

    class Capture(BaseHTTPRequestHandler):
        def do_POST(self):
            phase = self.path.removeprefix("/")
            if phase not in PHASES:
                self.send_error(404)
                return
            path = args.output / (phase + ".png")
            try:
                subprocess.run(["xcrun", "simctl", "io", args.device, "screenshot", str(path)],
                               check=True, timeout=120)
                data = path.read_bytes()
                if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                    raise ValueError("missing simulator framebuffer")
            except (OSError, subprocess.SubprocessError, ValueError) as error:
                self.send_error(500, str(error))
                return
            self.send_response(200)
            self.send_header("Content-Type", "image/png")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with HTTPServer(("127.0.0.1", 0), Capture) as server:
        (args.output / "capture-port").write_text(str(server.server_port))
        server.serve_forever()


if __name__ == "__main__":
    main()
