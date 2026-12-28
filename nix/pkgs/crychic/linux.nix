{
  lib,
  replaceVarsWith,
  unwrapped,
}:
appID: rec {
  desktopItem = replaceVarsWith {
    name = "${appID}.desktop";
    src = ../../../assets/contrib/linux/crychic.moe.desktop.in;
    dir = "share/applications";
    replacements = {
      inherit appID;
      inherit (unwrapped.meta) description;
    };
  };
  metainfo = replaceVarsWith {
    name = "${unwrapped.metainfoID}.metainfo.xml";
    src = ../../../assets/contrib/linux/moe.crychic.crychic.metainfo.xml.in;
    dir = "share/metainfo";
    replacements = {
      inherit appID;
      inherit (unwrapped) metainfoID;
      inherit (unwrapped.meta) description;
    };
  };
  # The desktop entry, AppStream metadata and icons, under root/share.
  installDesktopFiles = root: ''
    install -Dm644 -t "${root}/share/applications" \
      ${desktopItem}/share/applications/*.desktop
    install -Dm644 -t "${root}/share/metainfo" \
      ${metainfo}/share/metainfo/*.metainfo.xml
    install -Dm644 ${../../../assets/logo/linux/hicolor/scalable/apps/crychic.svg} \
      "${root}/share/icons/hicolor/scalable/apps/${appID}.svg"
    install -Dm644 ${../../../assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg} \
      "${root}/share/icons/hicolor/symbolic/apps/${appID}-symbolic.svg"
  '';
  install = ''
    install -Dm755 ${lib.getExe unwrapped} "$root/bin/crychic"
  ''
  + installDesktopFiles "$root"
  + ''
    install -Dm644 ${../../../LICENSE} "$root/share/licenses/crychic/LICENSE"
    install -Dm644 ${unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      "$root/share/licenses/crychic/THIRD_PARTY_NOTICES.txt"
  '';
}
