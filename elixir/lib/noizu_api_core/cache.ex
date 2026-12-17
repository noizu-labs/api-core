defmodule NoizuApiCore.Cache do
  @moduledoc """
  Cache metadata builders (SPEC.md section 13, contract 0.3 section 4). The
  library builds `meta.cache`; it does not implement a cache.

  An entry is a map (atom or string keys) with `status`
  (`hit|miss|stale|revalidated|bypass`), `layer`, `stored_at` (RFC 3339),
  `expires_at` (nullable), `ttl_s` (nullable), `invalidation` (list),
  `origin_request_id` and optionally `vtags` (list).
  """

  import Plug.Conn

  alias NoizuApiCore.{CacheMeta, Resource}

  @doc """
  Aggregate entries into one `NoizuApiCore.CacheMeta` (`nil` for an empty
  list). opts: `:now` (`DateTime` or RFC 3339 string, default now) and
  `:vtags` (default `false`; the `vtags` field is only filled when `true`).
  """
  @spec aggregate([map], keyword) :: CacheMeta.t() | nil
  def aggregate(entries, opts \\ [])
  def aggregate([], _opts), do: nil

  def aggregate(entries, opts) when is_list(entries) do
    now = now(opts)
    entries = Enum.map(entries, &normalize/1)
    earliest = Enum.min_by(entries, & &1.stored_at_dt, DateTime)

    expiring =
      entries
      |> Enum.filter(& &1.expires_at)
      |> Enum.min_by(& &1.expires_at_dt, DateTime, fn -> nil end)

    ttls = for %{ttl_s: t} when is_integer(t) <- entries, do: t

    statuses = entries |> Enum.map(& &1.status) |> Enum.uniq()
    layers = entries |> Enum.map(& &1.layer) |> Enum.uniq()

    %CacheMeta{
      status: if(match?([_], statuses), do: hd(statuses), else: "partial"),
      layer: Enum.join(layers, "+"),
      stored_at: earliest.stored_at,
      expires_at: expiring && expiring.expires_at,
      ttl_s: if(ttls == [], do: nil, else: Enum.min(ttls)),
      age_s:
        max(Integer.floor_div(DateTime.diff(now, earliest.stored_at_dt, :millisecond), 1000), 0),
      invalidation: entries |> Enum.flat_map(& &1.invalidation) |> Enum.uniq() |> Enum.sort(),
      origin_request_id: earliest.origin_request_id,
      vtags:
        if(Keyword.get(opts, :vtags, false),
          do: entries |> Enum.flat_map(& &1.vtags) |> Enum.uniq() |> Enum.sort()
        )
    }
  end

  @doc "The per-item `_cache` value for one entry (same rules, never `partial`)."
  @spec item_cache(map, keyword) :: CacheMeta.t()
  def item_cache(entry, opts \\ []), do: aggregate([entry], opts)

  @doc """
  Copies of `items` with `_cache` added: `items[i]` gets `entries[i]`. Plain
  maps get `"_cache"` (or `:_cache` for atom-keyed maps); a
  `NoizuApiCore.Resource` gets it in `extra`. Lengths must match.
  """
  @spec with_item_cache([map], [map], keyword) :: [map]
  def with_item_cache(items, entries, opts \\ []) do
    if length(items) != length(entries) do
      raise ArgumentError,
            "with_item_cache/3 needs one entry per item (#{length(items)} items, #{length(entries)} entries)"
    end

    items
    |> Enum.zip(entries)
    |> Enum.map(fn {item, entry} -> put_cache(item, item_cache(entry, opts)) end)
  end

  defp put_cache(%Resource{extra: extra} = r, cache),
    do: %{r | extra: Map.put(extra, "_cache", cache)}

  defp put_cache(%{} = map, cache) do
    if Enum.any?(Map.keys(map), &is_atom/1) and not Enum.any?(Map.keys(map), &is_binary/1),
      do: Map.put(map, :_cache, cache),
      else: Map.put(map, "_cache", cache)
  end

  @doc """
  What the client asked for (SPEC.md section 13, Appendix A):
  `%{items:, vtags:, bypass:, vary:}`.

  opts: `:allow_vtags` (default `false`), `:allow_bypass` (default `true`).
  """
  @spec diagnostics(Plug.Conn.t(), keyword) :: %{
          items: boolean,
          vtags: boolean,
          bypass: boolean,
          vary: [String.t()]
        }
  def diagnostics(%Plug.Conn{} = conn, opts \\ []) do
    allow_vtags = Keyword.get(opts, :allow_vtags, false)
    allow_bypass = Keyword.get(opts, :allow_bypass, true)

    include =
      conn.query_string
      |> URI.query_decoder()
      |> Enum.flat_map(fn
        {"include", v} -> v |> String.split(",") |> Enum.map(&String.trim/1)
        _ -> []
      end)

    diag_header = get_req_header(conn, "x-cache-diagnostic")

    items =
      "cache.items" in include or
        Enum.any?(diag_header, &(&1 |> String.trim() |> String.downcase() == "items"))

    cache_control =
      conn
      |> get_req_header("cache-control")
      |> Enum.flat_map(&String.split(&1, ","))
      |> Enum.map(&(&1 |> String.trim() |> String.downcase()))

    bypass = allow_bypass and "no-cache" in cache_control

    vary =
      if(diag_header != [], do: ["X-Cache-Diagnostic"], else: []) ++
        if(bypass, do: ["Cache-Control"], else: [])

    %{items: items, vtags: allow_vtags and "cache.vtags" in include, bypass: bypass, vary: vary}
  end

  @doc "`entity:id@v<version>`."
  @vtag_version ~r/\A[0-9]+(\.[0-9]+)?\z/

  @spec format_vtag(String.t(), String.t() | integer, non_neg_integer() | float() | String.t()) ::
          String.t()
  def format_vtag(entity, id, version) when is_binary(version) do
    unless Regex.match?(@vtag_version, version),
      do: raise(ArgumentError, "vtag version #{inspect(version)} must match [0-9]+(\\.[0-9]+)?")

    "#{entity}:#{id}@v#{version}"
  end

  def format_vtag(entity, id, version), do: "#{entity}:#{id}@v#{version}"

  @doc """
  Split a vtag: `{:ok, %{entity:, id:, version:}}` or `{:error, :invalid_vtag}`.
  The entity is the text before the first `:`, the version the text after the
  last `@v` (`[0-9]+(\.[0-9]+)?`), the id the text between them. `version_text`
  is the exact text (authoritative); `version` is an integer for digit-only
  versions and a float for decimal ones.
  """
  @spec parse_vtag(String.t()) ::
          {:ok,
           %{
             entity: String.t(),
             id: String.t(),
             version: non_neg_integer() | float(),
             version_text: String.t()
           }}
          | {:error, :invalid_vtag}
  def parse_vtag(tag) when is_binary(tag) do
    with {colon, 1} <- :binary.match(tag, ":"),
         [_ | _] = matches <- :binary.matches(tag, "@v"),
         {at, 2} <- List.last(matches),
         true <- colon > 0 and at > colon + 1,
         text = binary_part(tag, at + 2, byte_size(tag) - at - 2),
         true <- Regex.match?(@vtag_version, text) do
      {:ok,
       %{
         entity: binary_part(tag, 0, colon),
         id: binary_part(tag, colon + 1, at - colon - 1),
         version:
           if(String.contains?(text, "."),
             do: String.to_float(text),
             else: String.to_integer(text)
           ),
         version_text: text
       }}
    else
      _ -> {:error, :invalid_vtag}
    end
  end

  def parse_vtag(_), do: {:error, :invalid_vtag}

  @doc "The unversioned tags (`entity:id`) of `vtags`, unique and sorted. Unparseable tags are dropped."
  @spec surrogate_keys([String.t()]) :: [String.t()]
  def surrogate_keys(vtags) do
    vtags
    |> Enum.flat_map(fn tag ->
      case parse_vtag(tag) do
        {:ok, %{entity: e, id: id}} -> [e <> ":" <> id]
        _ -> []
      end
    end)
    |> Enum.uniq()
    |> Enum.sort()
  end

  @doc """
  The CDN header for `vtags`: `{"surrogate-key", "a b"}` (default, space
  separated) or `{"cache-tag", "a,b"}` (`style: :cache_tag`). `nil` when
  there are no tags.
  """
  @spec cdn_header([String.t()], :surrogate_key | :cache_tag) :: {String.t(), String.t()} | nil
  def cdn_header(vtags, style \\ :surrogate_key) do
    case surrogate_keys(vtags) do
      [] -> nil
      keys when style == :cache_tag -> {"cache-tag", Enum.join(keys, ",")}
      keys -> {"surrogate-key", Enum.join(keys, " ")}
    end
  end

  # -- entries ---------------------------------------------------------------

  defp normalize(entry) do
    expires_at = field(entry, :expires_at)
    stored_at = field(entry, :stored_at)

    %{
      status: field(entry, :status),
      layer: field(entry, :layer),
      stored_at: stored_at,
      stored_at_dt: datetime!(stored_at),
      expires_at: expires_at,
      expires_at_dt: expires_at && datetime!(expires_at),
      ttl_s: field(entry, :ttl_s),
      invalidation: field(entry, :invalidation) || [],
      origin_request_id: field(entry, :origin_request_id),
      vtags: field(entry, :vtags) || []
    }
  end

  defp field(entry, key), do: Map.get(entry, key, Map.get(entry, Atom.to_string(key)))

  defp now(opts) do
    case Keyword.get(opts, :now) do
      nil -> DateTime.utc_now()
      %DateTime{} = dt -> dt
      s when is_binary(s) -> datetime!(s)
    end
  end

  defp datetime!(%DateTime{} = dt), do: dt

  defp datetime!(s) when is_binary(s) do
    case DateTime.from_iso8601(s) do
      {:ok, dt, _offset} ->
        dt

      {:error, reason} ->
        raise ArgumentError, "invalid RFC 3339 timestamp #{inspect(s)}: #{reason}"
    end
  end
end
