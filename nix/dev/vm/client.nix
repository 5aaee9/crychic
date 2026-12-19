# A Crychic client VM: a headless sway session with VNC that starts at boot.
# In a dev driver, crychic-mcp runs nsgo MCP on the checkout the host shares;
# in a check, crychic-env runs the packaged app in the session.
{
  lib,
  dev,
  crychic,
}:

{ pkgs, ... }:

{
  imports = [
    (import ./session.nix {
      inherit lib crychic;
      vnc = true;
    })
  ];

  virtualisation = {
    memorySize = 4096;
    cores = 4;
    diskSize = 8192;
    # The driver binds src and the Go caches at the host's paths, so Go's cache
    # keys match the host's and builds reuse what the host compiled, and binds
    # data/<node> at /var/lib/crychic. The guest runs as root: virtiofsd writes as
    # the host user whatever the guest uid is.
    sharedDirectories = lib.mkIf dev (
      lib.genAttrs [ "src" "gocache" "gomodcache" "data" ] (tag: {
        source = "$CRYCHIC_VM_${lib.toUpper tag}";
        target = "/mnt/${tag}";
        writable = true;
      })
    );
  };

  # Dev VMs reach the internet and the host (10.0.2.2) through QEMU's NAT.
  networking.interfaces.eth0.useDHCP = dev;

  environment.systemPackages = [
    pkgs.git
  ]
  ++ lib.optional dev (
    pkgs.writeShellApplication {
      name = "crychic-mcp";
      runtimeInputs = [
        pkgs.go
        pkgs.git
        pkgs.util-linux
      ];
      text = ''
        export CGO_ENABLED=0 GOTOOLCHAIN=auto
        # The checkout belongs to the host user.
        export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
        # shellcheck source=/dev/null
        . /run/crychic-vm.env
        # crychic-vm use points the server at a worktree inside the checkout.
        target=$(cat /run/crychic-vm.target 2>/dev/null || echo "$CRYCHIC_VM_SRC")
        cd "$target"
        # Two nsgo dev servers on one node would fight over .nsgo and the app's
        # single instance lock.
        exec 9>/run/crychic-mcp.lock
        if ! flock -n 9; then
          echo "crychic-mcp: another nsgo MCP server drives this node; use another node or crychic-vm --instance" >&2
          exit 1
        fi
        exec crychic-env go tool nsgo mcp ./cmd/crychic
      '';
    }
  )
  ++ lib.optional (!dev) crychic;
}
