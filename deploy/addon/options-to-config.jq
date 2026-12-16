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
# creates, so a decoder exploit cannot read /data (#717); with childUidCount 4 each concurrent child
# leases its own uid from 2001–2004, sharing gid 2001, so two children never share a uid (#1111).
# The 4 is the peak number of concurrent children (the scanner's two probes, never overlapping its
# one thumbnail or conversion) plus two spare uids for a quarantined one (#1159, ADR 0033, "Why
# four"); raise it with any stage's concurrency, or runs queue in the lease pool.
# The identity proxy is fixed at the Supervisor, 172.30.32.2, the one peer that replaces the
# X-Remote-User-* headers with the logged-in user's own (#1294): whoever is listed there reads the
# library with no credential, so it is not a list the form may grow, and it does not follow
# trusted_proxies, which only says whose X-Forwarded-For is read (#1584, ADR 0040).
# Every other server setting is an option,
# except the three README.md's parity table names as not offered (#44).
#
# The whole-number options are tested against null, not with `//`: a connection cap of 0 means no
# cap, which differs from the shipped default, so the server must see it; only an absent option
# means the default.

# setstr(key; value): {key: value} unless value is null, false or "", otherwise {}. Meant for the
# string options; the schema keeps any other type out.
def setstr(key; value): if (value // "") != "" then {(key): value} else {} end;
# setint(key; value): {key: value} when value is not null, 0 included, otherwise {}.
def setint(key; value): if value != null then {(key): value} else {} end;
# setlist(key; value): {key: value} when value has a length above zero (a non-empty list, for the
# list options the schema declares), otherwise {}.
def setlist(key; value): if ((value // []) | length) > 0 then {(key): value} else {} end;
# section(key): {key: .} when the input object has any key, otherwise {}.
def section(key): if length > 0 then {(key): .} else {} end;

{
  runtime: ({childUid: 2001, childGid: 2001, childUidCount: 4} + setint("memoryLimitMiB"; .memory_limit_mib)),
  http: (
    {addr: ":8080", identityProxies: ["172.30.32.2"]}
    + setint("maxConnections"; .max_connections)
    + setint("maxConnectionsPerAddress"; .max_connections_per_address)
    + setint("maxConnectionsPerAddressGroup"; .max_connections_per_address_group)
    + setlist("allowedHosts"; .allowed_hosts)
    + setlist("trustedProxies"; .trusted_proxies)
    + setlist("trustedHops"; .trusted_hops)
  ),
  data: {dir: "/data"},
  # Projected to the keys config.Library declares, so a key the form adds later is dropped here
  # instead of tripping the loader's unknown-key refusal. bareSeasonFolders is written only when
  # true: false is the server's default, and the loader refuses it on a movie root only when true.
  libraries: [(.libraries // [])[]
    | {name, type, path}
      + (if .bare_season_folders == true then {bareSeasonFolders: true} else {} end)]
}
# jq's object + is shallow: a section appended here replaces a same-named one above, so a new key
# under runtime, http, data or libraries goes inside that object, not out here.
+ (setstr("token"; .admin_token) | section("admin"))
+ ((setstr("level"; .log_level) + setstr("format"; .log_format)) | section("log"))
+ ((setstr("signingKey"; .signing_key)
    + setstr("lifetime"; .stream_lifetime)
    + setstr("idleTimeout"; .stream_idle_timeout))
    | section("streaming"))
# Empty is omitted like every string option, which matters more here than anywhere: in the server's
# file an empty scan.schedule turns the nightly rescan off, so a field left blank must mean the
# server's 03:00, and turning it off takes the word off (#44).
+ (setstr("schedule"; .scan_schedule) | section("scan"))
