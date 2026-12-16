# A Crychic client VM: a headless sway session with VNC that starts at boot.
# In a dev driver, crychic-mcp runs nsgo MCP on the checkout the host shares;
# in a check, crychic-env runs the packaged app in the session.
{
  lib,
  dev,
  crychic,
}:

{ pkgs, ... }:

let
  runtimeDir = "/run/crychic";
  dataDir = "/var/lib/crychic";

  # Fixed fonts, so the session renders the same on every host.
  fontsConf = pkgs.makeFontsConf {
    fontDirectories = with pkgs; [
      adwaita-fonts
      noto-fonts-cjk-sans
      noto-fonts-color-emoji
    ];
  };

  swayConfig = pkgs.writeText "crychic-sway.conf" ''
    xwayland disable
    default_border none
    output HEADLESS-1 mode 1280x800 scale 1
    exec ${lib.getExe pkgs.wayvnc} 127.0.0.1 5900
  '';

  # The session, the libraries the package wraps crychic with, and the data
  # directory in place of the XDG ones.
  sessionEnv = {
    XDG_RUNTIME_DIR = runtimeDir;
    WAYLAND_DISPLAY = "wayland-1";
    DBUS_SESSION_BUS_ADDRESS = "unix:path=${runtimeDir}/bus";
    FONTCONFIG_FILE = "${fontsConf}";
    LD_LIBRARY_PATH = lib.makeLibraryPath crychic.runtimeLibs;
    GST_PLUGIN_SYSTEM_PATH_1_0 = lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" crychic.gstPlugins;
    XDG_DATA_DIRS = "${crychic.glycinDataPath}:${crychic.gsettingsPath}";
    XDG_DATA_HOME = "${dataDir}/data";
    XDG_CONFIG_HOME = "${dataDir}/config";
    XDG_CACHE_HOME = "${dataDir}/cache";
    XDG_STATE_HOME = "${dataDir}/state";
    CRYCHIC_LOG_LEVEL = "debug";
  };

  exportSessionEnv = lib.concatLines (
    lib.mapAttrsToList (k: v: "export ${k}=${lib.escapeShellArg v}") sessionEnv
  );
in
{
  virtualisation = {
    memorySize = 4096;
    cores = 4;
    diskSize = 8192;
    # The driver binds src and the Go caches at the host's paths, so Go's cache
    # keys match the host's and builds reuse what the host compiled, and binds
    # data/<node> at ${dataDir}. The guest runs as root: virtiofsd writes as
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

  systemd.services.crychic-session = {
    description = "Headless Wayland session for Crychic";
    wantedBy = [ "multi-user.target" ];
    # sway runs exec lines through sh.
    path = [ pkgs.bash ];
    environment = {
      inherit (sessionEnv) XDG_RUNTIME_DIR DBUS_SESSION_BUS_ADDRESS FONTCONFIG_FILE;
      # wayvnc fails to start when it cannot resolve its config directory.
      HOME = "/root";
      WLR_BACKENDS = "headless";
      WLR_RENDERER = "pixman";
      WLR_LIBINPUT_NO_DEVICES = "1";
    };
    serviceConfig = {
      RuntimeDirectory = "crychic";
      ExecStart = pkgs.writeShellScript "crychic-session" ''
        ${pkgs.dbus}/bin/dbus-daemon --session --nofork --nopidfile \
          --address=${sessionEnv.DBUS_SESSION_BUS_ADDRESS} &
        exec ${lib.getExe pkgs.sway} --config ${swayConfig}
      '';
      Restart = "on-failure";
    };
  };

  environment.systemPackages = [
    pkgs.git
    pkgs.grim
    (pkgs.writeShellApplication {
      name = "crychic-env";
      text = ''
        ${exportSessionEnv}
        mkdir -p "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_STATE_HOME"
        exec "$@"
      '';
    })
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
