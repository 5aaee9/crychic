# Crychic in NixOS VMs. A scenario builds two things from one definition: a
# check that runs `setup` and then `script`, and `.dev`, a driver that runs
# `setup` and then keeps the VMs up for crychic-vm (cli.nix).
{
  lib,
  testers,
  crychic,
}:

{
  name,
  clients ? [ "client" ],
  nodes ? { },
  setup ? "",
  script ? "",
}:

let
  machines = "[${lib.concatStringsSep ", " clients}]";

  mkTest =
    dev:
    testers.runNixOSTest {
      name = "crychic-${name}${lib.optionalString dev "-dev"}";
      sshBackdoor.enable = dev;
      nodes =
        lib.listToAttrs (
          map (n: lib.nameValuePair n (import ./client.nix { inherit lib dev crychic; })) clients
        )
        // nodes;
      testScript =
        builtins.readFile ./matrix.py
        + ''
          start_all()
          for m in ${machines}:
              m.wait_for_unit("multi-user.target", timeout=300)
              m.wait_for_file("/run/crychic/wayland-1", timeout=60)
              m.wait_for_open_port(5900, timeout=60)
        ''
        + lib.optionalString dev ''
          import json, os, pathlib, shlex, time
          state = pathlib.Path(os.environ["CRYCHIC_VM_STATE"])
          paths = {tag: os.environ[f"CRYCHIC_VM_{tag.upper()}"] for tag in ("src", "gocache", "gomodcache")}
          env = "".join(f"export {k}={shlex.quote(v)}\n" for k, v in [
              ("CRYCHIC_VM_SRC", paths["src"]), ("GOCACHE", paths["gocache"]), ("GOMODCACHE", paths["gomodcache"])])
          for m in ${machines}:
              for tag, p in paths.items():
                  m.succeed(f"mkdir -p {shlex.quote(p)} && mount --bind /mnt/{tag} {shlex.quote(p)}")
              m.succeed(f"mkdir -p /mnt/data/{m.name} /var/lib/crychic && mount --bind /mnt/data/{m.name} /var/lib/crychic")
              m.succeed(f"printf %s {shlex.quote(env)} > /run/crychic-vm.env")
        ''
        + setup
        + (
          if dev then
            ''
              # Clients first, so crychic-vm mcp picks one by default.
              nodes = {m.name: m.ssh_backdoor_command().split("vsock-mux/", 1)[1]
                       for m in [${lib.concatStringsSep ", " (clients ++ lib.attrNames nodes)}]}
              (state / "nodes.json").write_text(json.dumps(nodes))
              print("crychic-vm: ready", flush=True)
              while True:
                  time.sleep(3600)
            ''
          else
            script
        );
    };
in
mkTest false // { dev = (mkTest true).driver; }
