# Translates the Supervisor's /data/options.json into the server's configuration document.
#
# The output is JSON, which the server's YAML decoder reads as it is (JSON is a subset of YAML). The
# decoder refuses unknown keys, so every key written here is one internal/config declares. Optional
# options left empty on the add-on form are omitted rather than written blank: a blank log level
# is a startup error, and an absent one falls back to the server's default.
#
# jq writes U+0085, U+2028 and U+2029 raw, and YAML reads those as line breaks, which would change
# the value they sit in. The loader refuses a document holding any of them, so an option holding one
# fails the start instead of loading altered (#718). `jq -a` is not an escape hatch: its surrogate
# escapes for astral characters are refused by the YAML decoder.
#
# Fixed by the add-on rather than offered as options: the data directory is /data, the directory the
# Supervisor persists and backs up; the listen address is :8080, the port config.yaml maps; and
# the ffprobe/ffmpeg children run as mediachild, uid and gid 2001, the account the Dockerfile
# creates, so a decoder exploit cannot read /data (#717).
{
  runtime: {childUid: 2001, childGid: 2001},
  http: (
    {addr: ":8080"}
    + (if ((.allowed_hosts // []) | length) > 0 then {allowedHosts: .allowed_hosts} else {} end)
    + (if ((.trusted_proxies // []) | length) > 0 then {trustedProxies: .trusted_proxies} else {} end)
    + (if ((.trusted_hops // []) | length) > 0 then {trustedHops: .trusted_hops} else {} end)
  ),
  data: {dir: "/data"},
  # Projected to the three keys config.Library declares, so a key the form adds later is dropped
  # here instead of tripping the loader's unknown-key refusal.
  libraries: [(.libraries // [])[] | {name, type, path}]
}
+ (if (.admin_token // "") != "" then {admin: {token: .admin_token}} else {} end)
+ (if (.log_level // "") != "" then {log: {level: .log_level}} else {} end)
