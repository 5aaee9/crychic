# Crychic in NixOS VMs. Each scenario builds two things from one definition:
# a check that runs `setup` and `script` and stores what the clients logged,
# and `.dev`, a driver that runs `setup`, then keeps the VMs up with the
# checkout shared in, so nsgo MCP can drive the live source over the SSH
# backdoor and each client's VNC is on the host.
{
  lib,
  testers,
  go,
  git,
  crychic,
  crychic-headless,
}:

{
  name,
  clients ? [ "client" ],
  nodes ? { },
  setup ? "",
  script ? "",
}:

let
  vncPort = index: 5901 + index;

  clientModule =
    dev: index:
    { pkgs, ... }:
    {
      virtualisation = {
        memorySize = 4096;
        cores = 4;
        diskSize = 8192;
        forwardPorts = lib.optional dev {
          from = "host";
          host.address = "127.0.0.1";
          host.port = vncPort index;
          guest.port = 5900;
        };
        # The driver binds these at the host's paths, so Go's cache keys match
        # the host's and builds reuse what the host compiled. nsgo dev writes
        # its build state under cmd/crychic/.nsgo.
        sharedDirectories = lib.mkIf dev (
          lib.genAttrs [ "src" "gocache" "gomodcache" ] (tag: {
            source = "$CRYCHIC_VM_${lib.toUpper tag}";
            target = "/mnt/${tag}";
            writable = true;
          })
        );
      };

      # The dev VMs reach the host's homeserver and the internet through QEMU's NAT.
      networking.interfaces.eth0.useDHCP = dev;
      networking.firewall.allowedTCPPorts = lib.optional dev 5900;

      environment.systemPackages = [
        crychic-headless
        (pkgs.writeShellApplication {
          name = "crychic-mcp";
          runtimeInputs = [
            go
            git
            crychic-headless
          ];
          text = ''
            export LD_LIBRARY_PATH="${lib.makeLibraryPath crychic.runtimeLibs}"
            export GST_PLUGIN_SYSTEM_PATH_1_0="${
              lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" crychic.gstPlugins
            }"
            export XDG_DATA_DIRS="${crychic.glycinDataPath}:${crychic.gsettingsPath}"
            export CGO_ENABLED=0 GOTOOLCHAIN=auto
            # The checkout belongs to the host user, and root runs the build.
            export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
            export CRYCHIC_VNC_ADDR=0.0.0.0
            # shellcheck source=/dev/null
            . /run/crychic-vm.env
            cd "$CRYCHIC_VM_SRC"
            exec crychic-headless go tool nsgo mcp ./cmd/crychic
          '';
        })
      ]
      ++ lib.optional (!dev) crychic;
    };

  mkTest =
    dev:
    testers.runNixOSTest {
      name = "crychic-${name}${lib.optionalString dev "-dev"}";
      sshBackdoor.enable = dev;
      nodes =
        lib.listToAttrs (lib.imap0 (i: n: lib.nameValuePair n (clientModule dev i)) clients) // nodes;
      testScript = ''
        start_all()
        ${lib.concatMapStrings (n: "${n}.wait_for_unit(\"multi-user.target\")\n") clients}
        ${setup}
      ''
      + (
        if dev then
          ''
            import os, pathlib, shlex, time
            state = pathlib.Path(os.environ["CRYCHIC_VM_STATE"])
            paths = {tag: os.environ[f"CRYCHIC_VM_{tag.upper()}"] for tag in ("src", "gocache", "gomodcache")}
            env = "".join(f"export {k}={shlex.quote(v)}\n" for k, v in [
                ("CRYCHIC_VM_SRC", paths["src"]), ("GOCACHE", paths["gocache"]), ("GOMODCACHE", paths["gomodcache"])])
            for m in [${lib.concatMapStringsSep ", " (n: n) clients}]:
                for tag, p in paths.items():
                    m.succeed(f"mkdir -p {shlex.quote(p)} && mount --bind /mnt/{tag} {shlex.quote(p)}")
                m.succeed(f"cat > /run/crychic-vm.env <<'EOF'\n{env}EOF")
            ${lib.concatImapStrings (i: n: ''
              (state / "${n}.ssh").write_text(${n}.ssh_backdoor_command() + "\n")
              print("${n}: VNC 127.0.0.1:${toString (vncPort (i - 1))}, " + ${n}.ssh_backdoor_command())
            '') clients}
            (state / "ready").touch()
            while True:
                time.sleep(3600)
          ''
        else
          script
      );
    };
in
mkTest false // { dev = (mkTest true).driver; }
