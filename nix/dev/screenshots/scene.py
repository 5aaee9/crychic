def seed(hs, matrix_register, matrix_login, matrix_api):
    tokens = {}
    for user, name in [
        ("alice", "Alice Lin"),
        ("bob", "Bob Chen"),
        ("carol", "Carol Sato"),
    ]:
        matrix_register(hs, user)
        tokens[user] = matrix_login(hs, user)
        matrix_api(
            hs,
            "PUT",
            f"/_matrix/client/v3/profile/@{user}:hs/displayname",
            {"displayname": name},
            tokens[user],
        )

    for name, preview in [
        ("Design", "The new icons are ready."),
        ("Releases", "Friday works for me."),
        ("Crychic", "Good morning! Who wants to try the latest build?"),
    ]:
        room = matrix_api(
            hs,
            "POST",
            "/_matrix/client/v3/createRoom",
            {
                "name": name,
                "preset": "private_chat",
                "invite": ["@bob:hs", "@carol:hs"],
            },
            tokens["alice"],
        )["room_id"]
        for user in ("bob", "carol"):
            matrix_api(hs, "POST", f"/_matrix/client/v3/join/{room}", {}, tokens[user])
        send = f"/_matrix/client/v3/rooms/{room}/send"
        first = matrix_api(
            hs,
            "PUT",
            f"{send}/m.room.message/1",
            {"msgtype": "m.text", "body": preview},
            tokens["bob"],
        )

    matrix_api(
        hs,
        "PUT",
        f"{send}/m.room.message/2",
        {
            "msgtype": "m.text",
            "body": "Count me in! How do I build it locally?",
            "m.relates_to": {"m.in_reply_to": {"event_id": first["event_id"]}},
        },
        tokens["carol"],
    )
    code = "nix build .#crychic"
    reply = matrix_api(
        hs,
        "PUT",
        f"{send}/m.room.message/3",
        {
            "msgtype": "m.text",
            "body": f"From the project directory:\n{code}",
            "format": "org.matrix.custom.html",
            "formatted_body": f"<p>From the project directory:</p><pre><code>{code}</code></pre>",
        },
        tokens["alice"],
    )
    matrix_api(
        hs,
        "PUT",
        f"{send}/m.reaction/4",
        {
            "m.relates_to": {
                "rel_type": "m.annotation",
                "event_id": reply["event_id"],
                "key": "🎉",
            },
        },
        tokens["carol"],
    )
    matrix_api(
        hs,
        "PUT",
        f"{send}/m.room.message/5",
        {"msgtype": "m.text", "body": "Thanks! I'll try it after lunch."},
        tokens["carol"],
    )
