{
  writeShellApplication,
  go,
  gh,
  matrix-spec-main,
}:

writeShellApplication {
  name = "matrix-drift";
  meta.description = "Compare the Matrix spec and MSC registry with upstream";
  runtimeInputs = [
    go
    gh
  ];
  text = ''
    export MATRIX_SPEC_MAIN=${matrix-spec-main}
    export CGO_ENABLED=0 GOTOOLCHAIN=auto
    exec go run ./internal/msc/internal/drift "$@"
  '';
}
