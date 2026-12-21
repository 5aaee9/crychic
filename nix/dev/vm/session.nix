{
  lib,
  crychic,
  scale ? 1,
  vnc ? false,
}:

{ pkgs, ... }:

let
  runtimeDir = "/run/crychic";
  dataDir = "/var/lib/crychic";

  # Fixed fonts, so the session renders the same on every host.
  fontsConf = pkgs.makeFontsConf {
    fontDirectories = with pkgs; [
      adwaita-fonts
      jetbrains-mono
      noto-fonts-cjk-sans
      noto-fonts-color-emoji
    ];
  };

  swayConfig = pkgs.writeText "crychic-sway.conf" ''
    xwayland disable
    default_border none
    output HEADLESS-1 mode ${toString (1280 * scale)}x${toString (800 * scale)} scale ${toString scale}
    ${lib.optionalString vnc "exec ${lib.getExe pkgs.wayvnc} 127.0.0.1 5900"}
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
    GIO_EXTRA_MODULES = crychic.gioModulesPath;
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
        # Crychic keeps its database keys in the Secret Service and needs an
        # unlocked default collection; --login creates and unlocks it.
        printf vm | ${pkgs.gnome-keyring}/bin/gnome-keyring-daemon --daemonize --login --components=secrets
        ${pkgs.gnome-keyring}/bin/gnome-keyring-daemon --start --components=secrets
        exec ${lib.getExe pkgs.sway} --config ${swayConfig}
      '';
      Restart = "on-failure";
    };
  };

  environment.systemPackages = [
    pkgs.grim
    (pkgs.writeShellApplication {
      name = "crychic-env";
      text = ''
        ${exportSessionEnv}
        mkdir -p "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_STATE_HOME"
        exec "$@"
      '';
    })
  ];
}
