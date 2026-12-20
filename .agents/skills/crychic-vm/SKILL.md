---
name: crychic-vm
description: Run Crychic in NixOS VMs to reproduce and check behaviour with real homeservers and several clients, drive the app through nsgo MCP, and turn a reproduction into a regression check. Use for UI debugging, multi-client or homeserver behaviour, and anything that needs an isolated account.
---

# Crychic VMs

Linux with KVM only. Scenarios live in `nix/dev/vm/scenarios/<name>.nix`; node modules in `nix/dev/vm/nodes/`.

## Interactive

```sh
nix run .#vm -- up [SCENARIO] [--src DIR] [--data DIR]   # default scenario: one client, no homeserver
nix run .#vm -- status                                   # running instances and their nodes
nix run .#vm -- vnc NODE [PORT]                          # VNC tunnel, no password; run it in the background
nix run .#vm -- ssh NODE [COMMAND]                       # root shell on a node
nix run .#vm -- down
```

- One instance per checkout (or `--instance NAME` before the command). One nsgo MCP server per node; a second one is refused.
- To drive a worktree, run `nix run .#vm -- use .worktree/NAME` (no argument: back to the checkout). It stops the running nsgo server; the next MCP call starts it on the worktree. Only directories inside the checkout work.
- The nsgo MCP server (`.mcp.json`) is `nix run .#vm -- mcp [NODE]`. It drives the first client, and starts `default` when no VM runs. To drive another scenario or worktree, `down`, then `up SCENARIO --src WORKTREE` before the MCP server starts.
- The checkout is shared live: saving a Go file rebuilds and restarts the app. A build error in the working tree shows in `status`; check uncommitted edits before blaming the VM.
- Go caches are the host's, so builds reuse what the host compiled. A cold cache takes about 15 minutes.
- `up`, `mcp` and long builds run in the background with the process tool. Never wait on them in a blocking shell.
- VMs reach the internet and the host at `10.0.2.2`. Nodes reach each other by name, e.g. `http://hs:8008`.
- App data is `DIR/NODE/` from `--data` or `CRYCHIC_VM_DATA`, else thrown away on `down`. Never use real accounts: register test users on a scenario homeserver.
- Logs: the app logs at debug level to the MCP server's stderr; the driver logs to `$XDG_RUNTIME_DIR/crychic-vm/driver.log`.

## Scenarios

```nix
{ nodes, ... }:
{
  clients = [ "alice" "bob" ];     # client VMs, each with its own session and VNC port
  nodes.hs = nodes.synapse;        # other VMs
  setup = ''                       # Python, runs in both modes
    matrix_wait(hs)
    matrix_register(hs, "alice")
  '';
  script = ''                      # Python, runs only in the check
    alice.succeed("crychic-env sh -c 'crychic >/tmp/crychic.log 2>&1 &'")
  '';
}
```

- Helpers from `nix/dev/vm/matrix.py`: `matrix_wait`, `matrix_register`, `matrix_login` (returns a token), `matrix_api(hs, method, path, body, token)`.
- `crychic-env CMD` runs CMD in a client's session, with its data directory.
- The check is `nix build .#vmTests.x86_64-linux.<name>`. It runs in the sandbox without internet, so every server it needs is a node. Files saved with `m.copy_from_machine(path, m.name)` end up in `result/`.
- Once an interactive reproduction is understood, write its steps into `script` so the check fails before the fix and passes after it.
