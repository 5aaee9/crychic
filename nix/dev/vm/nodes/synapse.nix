# A Synapse homeserver for scenarios, reachable as http://hs:8008 when the
# node is named hs. Registration is open and rate limits are off; the shared
# secret is only for these throwaway VMs.
{ config, pkgs, ... }:

{
  services.matrix-synapse = {
    enable = true;
    settings = {
      server_name = "hs";
      public_baseurl = "http://hs:8008/";
      database.name = "sqlite3";
      registration_shared_secret = "crychic-vm";
      enable_registration = true;
      enable_registration_without_verification = true;
      listeners = [
        {
          port = 8008;
          bind_addresses = [ "0.0.0.0" ];
          type = "http";
          tls = false;
          x_forwarded = false;
          resources = [
            {
              names = [ "client" ];
              compress = false;
            }
          ];
        }
      ];
      rc_message = {
        per_second = 1000;
        burst_count = 1000;
      };
      rc_registration = {
        per_second = 1000;
        burst_count = 1000;
      };
      rc_login = {
        address = {
          per_second = 1000;
          burst_count = 1000;
        };
        account = {
          per_second = 1000;
          burst_count = 1000;
        };
        failed_attempts = {
          per_second = 1000;
          burst_count = 1000;
        };
      };
    };
  };

  networking.firewall.allowedTCPPorts = [ 8008 ];
  environment.systemPackages = [
    pkgs.curl
    # register_new_matrix_user
    config.services.matrix-synapse.package
  ];
}
