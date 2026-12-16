# Two clients and a homeserver with alice and bob in a DM. Log in at
# http://hs:8008 as alice or bob, password "password".
{ nodes, ... }:

{
  clients = [
    "alice"
    "bob"
  ];
  nodes.hs = nodes.synapse;
  setup = ''
    matrix_wait(hs)
    for user in ("alice", "bob"):
        matrix_register(hs, user)
    alice_token = matrix_login(hs, "alice")
    bob_token = matrix_login(hs, "bob")
    room = matrix_api(hs, "POST", "/_matrix/client/v3/createRoom",
        {"preset": "trusted_private_chat", "is_direct": True, "invite": ["@bob:hs"]}, alice_token)["room_id"]
    matrix_api(hs, "POST", f"/_matrix/client/v3/join/{room}", {}, bob_token)
    matrix_api(hs, "PUT", f"/_matrix/client/v3/rooms/{room}/send/m.room.message/seed",
        {"msgtype": "m.text", "body": "hello from alice"}, alice_token)
  '';
  # The packaged app starts in each session and stays up.
  script = ''
    for m in (alice, bob):
        m.succeed("crychic-env sh -c 'crychic >/tmp/crychic.log 2>&1 &'")
    for m in (alice, bob):
        m.wait_until_succeeds("pgrep -x crychic || pgrep -f bin/.crychic-wrapped", timeout=60)
        m.sleep(10)
        m.succeed("pgrep -f crychic")
        m.succeed("crychic-env grim /tmp/screen.png")
        m.copy_from_machine("/tmp/screen.png", m.name)
        m.copy_from_machine("/tmp/crychic.log", m.name)
  '';
}
