{ fetchFromGitHub }:

fetchFromGitHub {
  owner = "dkaraush";
  repo = "tinyasr";
  rev = "39021c5372df3d311c9968583c60331e03ab097b";
  # The repository stores ~1.27 GiB of model weights under models/; fetch only
  # the Rust engine sources, C headers, and license.
  sparseCheckout = [
    "Cargo.toml"
    "LICENSE"
    "include"
    "src"
  ];
  hash = "sha256-xqrJier34bpUCI5ifA50uxItzYKR1Su/H10eKitqNao=";
}
