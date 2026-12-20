{
  writeShellApplication,
  coreutils,
  go,
  gh,
  matrix-spec-main,
}:

writeShellApplication {
  name = "matrix-drift";
  meta.description = "Compare the Matrix spec and MSC registry with upstream";
  runtimeInputs = [
    coreutils
    go
    gh
  ];
  text = ''
    export MATRIX_SPEC_MAIN=${matrix-spec-main}
    export CGO_ENABLED=0 GOTOOLCHAIN=auto
    bin=$(mktemp)
    trap 'rm -f "$bin"' EXIT
    go build -o "$bin" ./internal/msc/internal/drift
    "$bin" "$@"
  '';
}
