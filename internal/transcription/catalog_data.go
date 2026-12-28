// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

// Pinned Hugging Face revision of TelegramMessenger/TinyASR compatible with
// TinyASR C ABI v10.
const DefaultRevision = "7a22af6ecb5b28aab96afb92be6b528b079a4d7d"
const DefaultBaseURL = "https://huggingface.co/TelegramMessenger/TinyASR/resolve/" + DefaultRevision + "/"

// AssetSpec describes one immutable gzipped model asset in the catalog.
// UnpackedSize is the decompressed size recorded in the gzip trailer; an
// installed file of any other size is damaged.
type AssetSpec struct {
	ID             string
	LocalName      string
	RemotePath     string
	CompressedSize int64
	UnpackedSize   int64
	CompressedHash string
}

// PackSpec describes one ASR language pack and the canonical TinyASR language
// codes it serves.
type PackSpec struct {
	AssetSpec
	Languages []string
}

func tzfPack(id string, size, unpacked int64, hash string, langs ...string) PackSpec {
	return PackSpec{
		AssetSpec: AssetSpec{
			ID:             id,
			LocalName:      id + ".tzf",
			RemotePath:     "models/" + id + ".tzf.gz",
			CompressedSize: size,
			UnpackedSize:   unpacked,
			CompressedHash: hash,
		},
		Languages: langs,
	}
}

var (
	VADAsset = AssetSpec{
		ID:             "silero_vad",
		LocalName:      "silero_vad.onnx",
		RemotePath:     "models/silero_vad.onnx.gz",
		CompressedSize: 1936861,
		UnpackedSize:   2204103,
		CompressedHash: "4f4fd094f7d05a852d037c5c190c91fd2c0b87047f4f788da63ad7322e7fbc13",
	}
	LIDAsset = AssetSpec{
		ID:             "tinylid",
		LocalName:      "tinylid.bin",
		RemotePath:     "models/tinylid.bin.gz",
		CompressedSize: 3877996,
		UnpackedSize:   4443098,
		CompressedHash: "40237963d6012b31ac8a62a3efe887f0a1a1a07ed6dd99bf0b3e48b739029876",
	}
	ParaAsset = AssetSpec{
		ID:             "tinypar",
		LocalName:      "tinypar.tpar",
		RemotePath:     "models/tinypar.tpar.gz",
		CompressedSize: 714826,
		UnpackedSize:   809036,
		CompressedHash: "cc84c450dd4e4fd84932e09f1e4154cced22ce2026a2e949d26ceeca072a4d50",
	}
)

var builtinPacks = []PackSpec{
	tzfPack("am", 36730123, 41182851, "51a75b6df8bdc1b1d220015c5a9849499dfe63b8e1c59b7e9d4fa5777f6bb827", "am"),
	tzfPack("ar", 31288180, 47732701, "ab77dcb6a17fd2b4b0d0ecf1534f6b1147ab28dbabcd6e5a4c4340bdd5eeb4e3", "ar", "ar-EG", "ar-Levantine", "ar-Gulf", "ar-IQ", "ar-MA", "ar-DZ", "ar-TN", "ar-LY", "ar-SD", "ar-YE", "ar-MR"),
	tzfPack("be", 36771925, 41182431, "550c75a2e67f7d9a8f9a294a30d174ea3d4e6823035ce7905581f034c406f744", "be"),
	tzfPack("bg-sr-hr-bs-sl-mk", 36792910, 41178617, "5a0818f88129b4ca15a6e5684901329a056661d9b8b8025d69ac8bb242d9d189", "bg", "sr", "sr_latn", "hr", "bs", "sl", "mk"),
	tzfPack("bn", 35834382, 40115488, "acf676cdf33b97072f83224a5af7af105f1a4d86d7e448b6a4afc5d387cba791", "bn"),
	tzfPack("el", 35845004, 40113843, "d3f8672c1908d2bcc34c92ee33b32ea89deea0c0e94559b923d5b4a7f3cc2361", "el"),
	tzfPack("en-es-it-pt", 32201841, 36923569, "7f2dcfcf16abd076769291aff538afa48ae08697c1ec69b90c7b9896f28b2e20", "en", "es", "it", "pt"),
	tzfPack("en-fa", 30111631, 34619127, "026ec5da9f9eede7619f2c18e1fe2766a389dd6368f998572d2edc7cb9e36411", "en", "fa"),
	tzfPack("en-km", 30127841, 34618350, "3c967ecf85208ef859f8610084df306b844f01a82f072aeda1413f960774d590", "en", "km"),
	tzfPack("en-ru-uk", 33400935, 38257705, "5215d4e6c90b9c119f1267862d83833ba5b6ea9c28c5df4ebefe4265e26f2f53", "en", "ru", "uk"),
	tzfPack("fa", 35815690, 40114515, "88dce8f9af55e337f325834222808017fe5764a35e5a8ac52375b4779808e71f", "fa"),
	tzfPack("fr-de", 32274593, 37013290, "bad824503ae2250abab9004e36e863746e540209e01200a2294314e185a6b226", "fr", "de"),
	tzfPack("gu-bn-pa-si-or-as", 38290793, 42788832, "5199fb8981ed019731d7baa1b078043607814b9c10ee76f0ef741a4583d9c83d", "gu", "bn", "pa", "si", "or", "as"),
	tzfPack("he", 37799563, 42249722, "dcda824d137c690816796803af6dfccaab82beb3a1d9387e446803b12aa2d365", "he"),
	tzfPack("hi-mr-ur", 31845582, 42916681, "e3e961db0dfb0fc7508b70015280a1e7aae97d5a458840ca08b7d475e59a94ed", "hi", "hi-Deva", "mr", "mr-Deva", "ur"),
	tzfPack("hu-fi-et", 37774766, 42240304, "1a9748a89206e1dd0d34111d36e9c26e6ce81118da9258287601adcaaebca353", "hu", "fi", "et"),
	tzfPack("id-ms", 31307736, 37020915, "5f4dc3a9a59b4ffbac3dfcef3cbd487c1859cb3967f38c1400e7a85230ae7eac", "id", "ms"),
	tzfPack("ja", 38764152, 43302166, "a45ae9ceefd835f445129186d305162ee40a2c7603b2c8bd762e4a51cbb303d7", "ja", "ja-Hira", "ja-Kana"),
	tzfPack("ka-hy", 36813389, 41183471, "28977ea8f4dae34968e1bc8f717dc8c34773fdbad97e5991c4fa369e22e5d73b", "ka", "hy"),
	tzfPack("kk-ky", 37766858, 42249763, "9af0bc3bb49824d7c5e02a9f81118b19d5d8984af75479a8ab18e8e0ccc7bd12", "kk", "ky"),
	tzfPack("ko", 37771646, 42241406, "90628502ceb88b0d06f7d47a0d01f2a2c5be7ff5df940050c8a58837396a24f0", "ko"),
	tzfPack("ku", 36787158, 41178347, "142e1985f19571e75761fecd7d40d27d67f6c21090e4245cdebbb28205b08ae8", "ku-Kurmanji", "ku-Sorani"),
	tzfPack("lt-lv", 36807639, 41175992, "908d833e27a77289c20ff114b9567e45836d33eb7b79af037df649906b7d6991", "lt", "lv"),
	tzfPack("mn", 36715471, 41184009, "4ad0c074a4996f2e7de27a96504b5967fb53dc218b1c701c7c7b34d87f50f295", "mn"),
	tzfPack("my", 35838550, 40117529, "d0deec7b8c745e5f66424c3b98e745d300b0c5f881372a040216dfcbdffda7ce", "my"),
	tzfPack("nl-sv-no-da-is-af", 38278216, 42774575, "f3953e13b986071c11fc333ae6d9ca973fc0a67e9364fb5203e4ac7082e8d234", "nl", "sv", "no-Bokmål", "no-Nynorsk", "da", "is", "af"),
	tzfPack("pl-cs-sk", 31813763, 39697123, "66ecf9a7b787e9dc77e8b1eb56357e38f309101ea8c531825b34961f8da891fd", "pl", "cs", "sk"),
	tzfPack("ro-sq", 36809390, 41175750, "3ded1e7a2330cf38ebabbf1521d90f91ab6f3c32fbf01be009910fc190546d91", "ro", "sq"),
	tzfPack("ta-te-kn-ml", 38749394, 43324246, "650a602c38c3472f0edc7aed79419fa059dc1b8887dc2e49e2333503add04853", "ta", "te", "kn", "ml"),
	tzfPack("tg", 36742394, 41182427, "362f72d70df36b7c7dfeb78b440165d2c3035468dcb39eed0997aa371ebe2f69", "tg"),
	tzfPack("th-lo", 36804870, 41183271, "0293cfe94a3a344c308365e348570427d6436f7bcc737da961d69eedc4c2b7d8", "th", "lo"),
	tzfPack("tk", 36778359, 41178490, "17c8a03f92f6a80f3d20536fea81b685b8fe801f7b2226c767cf0f27fb27c967", "tk"),
	tzfPack("tr-az", 31313496, 37020527, "8c24de3262e4615cb0734a32be7ebf9e48eaddf60d9a9bfd4f95d16bb0691a78", "tr", "az"),
	tzfPack("tt-ba", 37754681, 42248672, "3417ec872ce7cd9fff0935534a01d788d05b66d5c3e1b6c84f2b46d020442052", "tt", "ba"),
	tzfPack("uz", 34192838, 39151265, "28593eb4d94907077162a508c3953913e25ee1ae7e1c49888812e86e4a955546", "en", "uz-Latn", "uz-Latin-Russian", "uz-Cyrl"),
	tzfPack("vi", 36794068, 41179177, "57435cb0ccc03aabd571b15fe550dcb5474f7abc75d4e7f541aaa7d5cf6d25fe", "vi"),
	tzfPack("yue", 39728127, 44359429, "8e7cce5aed5c546930259bb7f0eb5073b72194c2a403775b5b30e00c32fec29e", "yue"),
	tzfPack("zh", 37248428, 49852403, "533cd1ccf30fc6f4e0308dfa81f80f0323bacc51a927c1850a24e7a8e176bb59", "zh-Hans", "zh-Hant"),
}
