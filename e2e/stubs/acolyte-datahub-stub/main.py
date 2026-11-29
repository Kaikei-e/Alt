"""alt-data-hub stand-in for the acolyte-orchestrator staging slice.

Speaks the one procedure the orchestrator's hydrator calls,
``services.datahub.v1.DataHubService/GetArticleContentByID``, with the Connect
unary JSON contract pinned in pacts/acolyte-orchestrator-alt-data-hub.json:

- mutual TLS on :9443, the client certificate verified against the slice CA
- the peer must be ``acolyte-orchestrator`` (the real service answers every other
  peer for this procedure with permission_denied)
- the article is returned only to its owner; an unknown id or another user's id answers
  ``{}``, exactly like the real handler, which returns no article for them

Articles come from the same seed file that fills Meilisearch, so the ids the gatherer
retrieves are the ids this answers for. Plain stdlib: nothing to install in the image.
"""

from __future__ import annotations

import gzip
import json
import os
import re
import ssl
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROCEDURE = "/services.datahub.v1.DataHubService/GetArticleContentByID"
ALLOWED_PEER = "acolyte-orchestrator"
UUID_RE = re.compile(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
HTTP_STATUS = {"invalid_argument": 400, "permission_denied": 403, "unimplemented": 404}


def html_body(content: str) -> str:
    return "".join(f"<p>{sentence}。</p>" for sentence in content.split("。") if sentence)


def load_articles(path: str) -> dict[str, dict]:
    with open(path, encoding="utf-8") as handle:
        docs = json.load(handle)
    return {
        doc["id"]: {
            "owner": doc["user_id"],
            "article": {
                "id": doc["id"],
                "title": doc["title"],
                "content": html_body(doc["content"]),
                "url": f"https://example.com/articles/{doc['id']}",
            },
        }
        for doc in docs
    }


def connect_error(code: str, message: str) -> tuple[int, dict]:
    return HTTP_STATUS[code], {"code": code, "message": message}


def answer(articles: dict[str, dict], path: str, peer: str | None, body: dict) -> tuple[int, dict]:
    if path != PROCEDURE:
        return connect_error("unimplemented", f"{path} is not served by this stub")
    if peer != ALLOWED_PEER:
        return connect_error("permission_denied", "peer is not allowed to call this procedure")
    article_id = body.get("articleId", "")
    if not article_id:
        return connect_error("invalid_argument", "article_id is required")
    user_id = body.get("userId", "")
    if not UUID_RE.match(user_id):
        return connect_error("invalid_argument", "user_id is required and must be a UUID")
    entry = articles.get(article_id)
    if entry is None or entry["owner"] != user_id:
        return 200, {}
    return 200, {"article": entry["article"]}


def peer_name(connection: object) -> str | None:
    cert = connection.getpeercert() if isinstance(connection, ssl.SSLSocket) else None
    for rdn in (cert or {}).get("subject", ()):
        for key, value in rdn:
            if key == "commonName":
                return value
    return None


def write_json(handler: BaseHTTPRequestHandler, status: int, payload: dict) -> None:
    data = json.dumps(payload).encode()
    handler.send_response(status)
    handler.send_header("Content-Type", "application/json")
    handler.send_header("Content-Length", str(len(data)))
    handler.end_headers()
    handler.wfile.write(data)


def datahub_handler(articles: dict[str, dict]) -> type[BaseHTTPRequestHandler]:
    class DataHubHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_POST(self) -> None:
            raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            if self.headers.get("Content-Encoding") == "gzip":
                raw = gzip.decompress(raw)
            try:
                body = json.loads(raw or b"{}")
            except json.JSONDecodeError:
                status, payload = connect_error("invalid_argument", "request body is not JSON")
            else:
                status, payload = answer(articles, self.path, peer_name(self.connection), body)
            write_json(self, status, payload)

    return DataHubHandler


class OpsHandler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        write_json(self, 200 if self.path == "/health" else 404, {"status": "ok"})

    def log_message(self, format: str, *args: object) -> None:
        return


def main() -> None:
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(os.environ["TLS_CERT_FILE"], os.environ["TLS_KEY_FILE"])
    context.load_verify_locations(os.environ["TLS_CA_FILE"])
    context.verify_mode = ssl.CERT_REQUIRED

    ops = ThreadingHTTPServer(("", 9110), OpsHandler)
    threading.Thread(target=ops.serve_forever, daemon=True).start()

    server = ThreadingHTTPServer(("", 9443), datahub_handler(load_articles(os.environ["SEED_DOCS_FILE"])))
    server.socket = context.wrap_socket(server.socket, server_side=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
