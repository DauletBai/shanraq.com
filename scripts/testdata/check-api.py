"""Check generated OpenAPI and exercise the upgraded starter on loopback."""
import http.client
import json
import os
import selectors
import subprocess
import sys


def require(ok, description):
    if not ok:
        raise ValueError(description)


def check_document(before, after, models):
    with open(before, encoding="utf-8") as f:
        old = json.load(f)
    with open(after, encoding="utf-8") as f:
        spec = json.load(f)
    require(old == spec, "OpenAPI changed during upgrade. Review both contracts.")
    require(spec["openapi"] == "3.1.0", "Unexpected OpenAPI version")
    problem = spec["components"]["schemas"]["Problem"]
    require(problem["required"] == ["error"], "Problem must require error")
    props = problem["properties"]
    require(props["error"]["type"] == "string", "Invalid error code type")
    fields = props["fields"]
    require(fields["type"] == "object" and fields["additionalProperties"]["type"] == "string",
            "Problem.fields must map field names to strings")
    for model in models:
        check_resource(spec, "/api/" + model)


def check_resource(spec, base):
    for path, verbs in [(base, ("get", "post")),
                        (base + "/{id}", ("get", "put", "delete"))]:
        for verb in verbs:
            responses = spec["paths"][path][verb]["responses"]
            content = responses["default"]["content"]["application/json"]
            require(content["schema"]["$ref"] == "#/components/schemas/Problem",
                    f"Missing Problem response for {verb} {path}")


def check_server(binary):
    # Avoid inheriting any application configuration or production credentials.
    env = {"HTTP_ADDR": "127.0.0.1:0", "PATH": os.environ["PATH"]}
    with subprocess.Popen([binary], stdout=subprocess.PIPE, env=env) as server:
        try:
            with selectors.DefaultSelector() as poll:
                poll.register(server.stdout, selectors.EVENT_READ)
                require(poll.select(10), "JetHTTP startup timed out")
            address = json.loads(server.stdout.readline())["addr"]
            host, port = address.split(":")
            require(host == "127.0.0.1", "Expected a loopback listener")
            cases = [
                ("POST", "", "{", 400, {"error": "invalid_json"}),
                ("POST", "", "{}", 422, {"error": "validation_failed", "fields": {"title": "required"}}),
                ("GET", "/1", None, 404, {"error": "not_found"}),
                ("GET", "?limit=no", None, 400, {"error": "invalid_query"}),
                ("GET", "/abc", None, 400, {"error": "invalid_item"}),
                ("POST", "", '{"title":"Go"}', 201, {"id": 1, "title": "Go"}),
                ("GET", "/1", None, 200, {"id": 1, "title": "Go"}),
                ("PUT", "/1", '{"title":"Jet"}', 200, {"id": 1, "title": "Jet"}),
                ("DELETE", "/1", None, 204, None),
                ("GET", "/1", None, 404, {"error": "not_found"}),
            ]
            client = http.client.HTTPConnection(host, int(port), timeout=5)
            try:
                for method, suffix, data, status, expected in cases:
                    headers = {"Content-Type": "application/json"} if data else {}
                    client.request(method, "/api/books" + suffix, data, headers)
                    r = client.getresponse()
                    raw = r.read()
                    label = f"{method} /api/books{suffix} returned {r.status} {raw!r}"
                    require(r.status == status, label)
                    if expected is None:
                        require(not raw, label)
                    else:
                        require(r.headers.get_content_type() == "application/json", label)
                        require(json.loads(raw) == expected, label)
            finally:
                client.close()
            print(f"{len(cases)} JetHTTP response checks passed")
        finally:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()


if __name__ == "__main__":
    target = sys.argv[3] if len(sys.argv) == 4 else None
    models = ("customers", "orders") if target == "--sales" else ("books",)
    check_document(sys.argv[1], sys.argv[2], models)
    if target and target != "--sales":
        check_server(target)
