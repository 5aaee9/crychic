# Helpers for scenario scripts. hs is the homeserver machine; calls run on it
# against http://localhost:8008.
import json as _json
import shlex as _shlex


def matrix_wait(hs):
    hs.wait_for_unit("matrix-synapse.service", timeout=300)
    hs.wait_until_succeeds(
        "curl -sf http://localhost:8008/_matrix/client/versions", timeout=120
    )


def matrix_register(hs, user, password="password"):
    hs.succeed(
        f"register_new_matrix_user -u {_shlex.quote(user)} -p {_shlex.quote(password)} "
        "--no-admin -k crychic-vm http://localhost:8008"
    )


def matrix_api(hs, method, path, body=None, token=None):
    cmd = f"curl -sf -X {method} http://localhost:8008{path}"
    if token:
        cmd += f" -H {_shlex.quote('Authorization: Bearer ' + token)}"
    if body is not None:
        cmd += (
            f" -H 'Content-Type: application/json' -d {_shlex.quote(_json.dumps(body))}"
        )
    out = hs.succeed(cmd)
    return _json.loads(out) if out.strip() else {}


def matrix_login(hs, user, password="password"):
    return matrix_api(
        hs,
        "POST",
        "/_matrix/client/v3/login",
        {
            "type": "m.login.password",
            "identifier": {"type": "m.id.user", "user": user},
            "password": password,
        },
    )["access_token"]
