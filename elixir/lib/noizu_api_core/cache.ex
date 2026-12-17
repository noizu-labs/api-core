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

  alias NoizuApiCore.{CacheMeta, ETag, Resource}
  alias NoizuApiCore.Cache.{Fragment, Lookup, Scope, Tag}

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

  # -- 0.4: fragment-aware caching (contract-0.4.md) ---------------------------

  @scope_key :noizu_api_core_cache_scope
  @conn_key :noizu_api_core_cache

  @doc "The scope installed in the current process (by `NoizuApiCore.Plug.Cache`), or `nil`."
  @spec scope() :: Scope.t() | nil
  def scope, do: Process.get(@scope_key)

  @doc "The scope stored in `conn.private` by `NoizuApiCore.Plug.Cache`, or `nil`."
  @spec scope(Plug.Conn.t()) :: Scope.t() | nil
  def scope(%Plug.Conn{private: private}), do: Map.get(private, @conn_key)

  @doc "Install `scope` in the current process (pass it to a spawned task and call this there)."
  @spec put_scope(Scope.t()) :: :ok
  def put_scope(%Scope{} = scope) do
    Process.put(@scope_key, scope)
    :ok
  end

  @doc "Remove the process scope. Does not stop it."
  @spec clear_scope() :: :ok
  def clear_scope do
    Process.delete(@scope_key)
    :ok
  end

  @doc "The `conn.private` key the scope is stored under."
  @spec conn_key() :: atom
  def conn_key, do: @conn_key

  @doc "Entries recorded so far by the process scope, in order (`[]` without a scope)."
  @spec entries() :: [map]
  def entries, do: if(s = scope(), do: Scope.entries(s), else: [])

  @doc "Later fetches in the process scope compute and record nothing."
  @spec disable() :: :ok
  def disable do
    if s = scope(), do: Scope.disable(s)
    :ok
  end

  @doc """
  Fetch a fragment (contract 0.4 section 4): bypass, get, compute, put,
  record. `fun` returns `{:ok, value}`, `{:error, reason}` or a bare value
  (taken as `{:ok, value}`); a raise becomes `{:error, exception}`. Errors
  are never cached.

  opts: `:scope` (default: the process scope).
  """
  @spec fetch(Fragment.t(), (-> term), keyword) :: {:ok, term} | {:error, term}
  def fetch(%Fragment{} = fragment, fun, opts \\ []) when is_function(fun, 0) do
    scope = Keyword.get_lazy(opts, :scope, &scope/0)
    store = scope && Map.get(scope.config.stores, fragment.group || "")

    cond do
      scope == nil or store == nil or Scope.disabled?(scope) -> compute(fun)
      scope.diagnostics.bypass -> fetch_bypass(scope, store, fragment, fun)
      true -> fetch_get(scope, store, fragment, fun)
    end
  end

  defp fetch_bypass(scope, store, fragment, fun) do
    with {:ok, value} <- compute(fun) do
      case encode_put(scope, store, fragment, value) do
        {:ok, entry} -> Scope.record(scope, relabel(entry, "bypass"))
        {:error, _} -> Scope.record(scope, synthetic(scope, fragment))
      end

      {:ok, value}
    end
  end

  defp fetch_get(scope, store, fragment, fun) do
    case safely(fn -> Scope.call(store, :get, [fragment], scope) end) do
      {:ok, {:hit, %Lookup{value: v, entry: e}}} -> hit(scope, store, fragment, fun, v, e)
      {:ok, {:hit, v, e}} -> hit(scope, store, fragment, fun, v, e)
      {:ok, :miss} -> miss(scope, store, fragment, fun)
      _error -> get_failed(scope, fragment, fun)
    end
  end

  defp hit(scope, store, fragment, fun, bytes, entry) do
    case safely(fn -> codec(scope, :decode, bytes) end) do
      {:ok, {:ok, value}} ->
        Scope.record(scope, entry)
        {:ok, value}

      _decode_failed ->
        miss(scope, store, fragment, fun)
    end
  end

  defp miss(scope, store, fragment, fun) do
    with {:ok, value} <- compute(fun) do
      case encode_put(scope, store, fragment, value) do
        {:ok, entry} -> Scope.record(scope, entry)
        {:error, _} -> Scope.record(scope, synthetic(scope, fragment))
      end

      {:ok, value}
    end
  end

  # Get failed: fail open and do not put (the backend is suspect).
  defp get_failed(scope, fragment, fun) do
    with {:ok, value} <- compute(fun) do
      Scope.record(scope, synthetic(scope, fragment))
      {:ok, value}
    end
  end

  defp encode_put(scope, store, fragment, value) do
    with {:ok, {:ok, bytes}} <- safely(fn -> codec(scope, :encode, value) end),
         {:ok, {:ok, entry}} <-
           safely(fn -> Scope.call(store, :put, [fragment, bytes], scope) end) do
      {:ok, entry}
    else
      _ -> {:error, :store_failed}
    end
  end

  defp codec(%Scope{config: %{codec: nil}} = scope, fun, arg),
    do: Scope.call(NoizuApiCore.Cache.JsonCodec, fun, [arg], scope)

  defp codec(%Scope{config: %{codec: codec}} = scope, fun, arg),
    do: Scope.call(codec, fun, [arg], scope)

  defp compute(fun) do
    case fun.() do
      {:ok, value} -> {:ok, value}
      {:error, reason} -> {:error, reason}
      value -> {:ok, value}
    end
  rescue
    e -> {:error, e}
  end

  defp safely(fun) do
    {:ok, fun.()}
  rescue
    e -> {:error, e}
  catch
    kind, reason -> {:error, {kind, reason}}
  end

  defp relabel(%{"status" => _} = entry, status), do: Map.put(entry, "status", status)
  defp relabel(entry, status), do: Map.put(entry, :status, status)

  # Contract section 4.1.
  defp synthetic(%Scope{request_id: request_id}, %Fragment{group: group}) do
    %{
      status: "bypass",
      layer: if(group in [nil, ""], do: "default", else: group),
      stored_at: DateTime.utc_now() |> DateTime.truncate(:second) |> DateTime.to_iso8601(),
      expires_at: nil,
      ttl_s: nil,
      invalidation: [],
      origin_request_id: request_id,
      vtags: []
    }
  end

  @doc """
  Invalidate tags (contract 0.4 section 5). Calls the configured invalidator,
  then the purger with the unique sorted `entity:id` keys. Returns `:ok`,
  `{:error, :no_cache_scope}`, or the error of the invalidator (no purge) or
  purger (the bump stays done).

  `tags` are `NoizuApiCore.Cache.Tag`, `{entity, id}` or maps. opts:
  `:scope` (default: the process scope).
  """
  @spec invalidate([Tag.t() | {term, term} | map], keyword) :: :ok | {:error, term}
  def invalidate(tags, opts \\ []) do
    case Keyword.get_lazy(opts, :scope, &scope/0) do
      nil -> {:error, :no_cache_scope}
      scope -> do_invalidate(scope, tags |> Enum.map(&Tag.cast/1) |> Enum.uniq())
    end
  end

  defp do_invalidate(%Scope{config: config} = scope, tags) do
    keys = tags |> Enum.map(&Tag.key/1) |> Enum.uniq() |> Enum.sort()

    with :ok <- step(config.invalidator, :invalidate, tags, scope) do
      step(config.purger, :purge, keys, scope)
    end
  end

  defp step(nil, _fun, _arg, _scope), do: :ok

  defp step(target, fun, arg, scope) do
    case Scope.call(target, fun, [arg], scope) do
      :ok -> :ok
      {:error, _} = error -> error
      other -> {:error, other}
    end
  end

  @doc """
  Revalidate without computing (contract 0.4 section 6): the weak ETag over
  the fragments' current vtags and whether the request's `If-None-Match`
  matches it. `{"", false}` without a scope or when a fragment's store lacks
  `NoizuApiCore.Cache.Versioned`; `{:error, reason}` when `versions/2` fails.
  Records nothing.
  """
  @spec revalidate(Plug.Conn.t(), [Fragment.t()]) ::
          {String.t(), boolean} | {:error, term}
  def revalidate(%Plug.Conn{} = conn, fragments) do
    scope = scope(conn) || scope()

    with %Scope{} <- scope,
         stores when is_list(stores) <- versioned_stores(scope, fragments),
         {:ok, vtags} <- collect_versions(scope, stores) do
      etag = revalidate_etag(vtags)
      {etag, ETag.matches?(get_req_header(conn, "if-none-match"), etag)}
    else
      nil -> {"", false}
      :unsupported -> {"", false}
      {:error, _} = error -> error
    end
  end

  @doc "The weak ETag for `vtags`: `W/\"<md5 hex of the sorted, unique vtags joined by newline>\"`."
  @spec revalidate_etag([String.t()]) :: String.t()
  def revalidate_etag(vtags) do
    digest =
      vtags
      |> Enum.uniq()
      |> Enum.sort()
      |> Enum.join("\n")
      |> then(&:crypto.hash(:md5, &1))
      |> Base.encode16(case: :lower)

    "W/\"" <> digest <> "\""
  end

  defp versioned_stores(scope, fragments) do
    pairs =
      for f <- fragments do
        {f, Map.get(scope.config.stores, f.group || "")}
      end

    if Enum.all?(pairs, fn {_f, s} -> Scope.exports?(s, :versions, 2) end),
      do: pairs,
      else: :unsupported
  end

  defp collect_versions(scope, pairs) do
    Enum.reduce_while(pairs, {:ok, []}, fn {fragment, store}, {:ok, acc} ->
      case safely(fn -> Scope.call(store, :versions, [fragment], scope) end) do
        {:ok, {:ok, vtags}} -> {:cont, {:ok, acc ++ vtags}}
        {:ok, {:error, _} = error} -> {:halt, error}
        {:error, e} -> {:halt, {:error, e}}
        {:ok, other} -> {:halt, {:error, other}}
      end
    end)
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
