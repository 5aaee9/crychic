{
  pkgs,
  lib,
  crychic,
  crychic-unwrapped,
}:
let
  app = crychic.override {
    crychic-unwrapped = crychic-unwrapped.overrideAttrs (old: {
      tags = old.tags ++ [
        "nsgodev"
        "nsgoautomation"
      ];
    });
  };
in
pkgs.testers.runNixOSTest {
  name = "crychic-screenshots";
  containers.hs = import ../vm/nodes/synapse.nix;
  containers.client =
    { containers, ... }:
    {
      # GLib's network monitor reports offline without a default route.
      networking.defaultGateway.address = containers.hs.networking.primaryIPAddress;
      imports = [
        (import ../vm/session.nix {
          inherit lib;
          crychic = app;
          scale = 2;
        })
      ];
      environment.systemPackages = [ app ];
    };
  testScript =
    builtins.readFile ../vm/matrix.py
    + builtins.readFile ./scene.py
    + ''
      start_all()
      matrix_wait(hs)
      seed(hs, matrix_register, matrix_login, matrix_api)
      client.wait_for_file("/run/crychic/wayland-1", timeout=60)
      client.succeed("crychic-env ${pkgs.python3}/bin/python ${./capture.py}", timeout=150)
      client.succeed(
          "for t in light dark; do ${lib.getExe' pkgs.libwebp "cwebp"} -quiet -lossless -z 9 /tmp/$t.png -o /tmp/$t.webp; done"
      )
      for theme in ("light", "dark"):
          client.copy_from_machine(f"/tmp/{theme}.webp", ".")
    '';
}
