defmodule NoizuApiCore.Plug.Render do
  @moduledoc """
  Render an `NoizuApiCore.Envelope` to a `Plug.Conn` response
  (SPEC.md sections 9, 14, 14.3).

  Status comes from `envelope.status`; the body is the Jason-encoded
  envelope with content type `application/json` (bare, no charset).

  Headers, only when applicable:

    * `content-language` — `meta.locale` (section 7.3 rule 4)
    * `etag` — the quoted resource `version`, when `data` is a
      `%NoizuApiCore.Resource{}` (section 9, section 14 table)
    * `location` — `opts[:location]` (section 9.2)
    * `retry-after` — integer seconds from the first issue carrying
      `retry_after_s` (429/503, section 14 table)
    * `deprecation` — `opts[:deprecation]`, else a deprecation-severity
      issue's `date` arg when present (section 14 table)
    * `allow` — `opts[:allow]`, a list of methods, joined as `"GET, POST"`
      (405 responses)
    * `vary` — always `Accept, Accept-Language, Authorization`
    * `x-request-id` — `meta.request.id` (section 12.2 rule 7)
    * `link` — opts `:link` (0.3, SPEC.md section 11.4): `true` builds the
      RFC 8288 value from `pagination` on the request path and query, a
      string is used as the base URL
    * `surrogate-key` / `cache-tag` — opts `:vtags` (a list of vtags) and
      `:cdn_header` (`:surrogate_key`, the default, or `:cache_tag`); sent
      even when the vtags are not in the body (SPEC.md section 13.2)

  Cache (0.4): `meta.cache` is set by the first that applies of opts
  `:cache_meta` (a `NoizuApiCore.CacheMeta`), `no_cache_meta: true` (nil), a
  `meta.cache` already on the envelope, and, when `NoizuApiCore.Plug.Cache`
  ran, the aggregate of the scope's recorded entries. With a scope
  `surrogate-key` / `cache-tag` carries the union of the entries' vtags and
  `vary` gains the diagnostics' headers. Explicit options apply with or
  without a scope: `no_surrogate_keys: true` suppresses the header and an
  explicit `:vtags` opt wins over the scope's entries. The 304 and problem
  paths emit no cache meta.

  Telemetry (0.3): when `NoizuApiCore.Plug.Request` ran, the first render
  fires `[:noizu_api_core, :request, :stop]` with `%{duration: native}` and
  metadata `request_id, parent_id, trace_id, method, path, received_at,
  status, outcome, kind, duration_ms, codes`.

  Negotiation (section 14.3): when the request's `Accept` header includes
  `application/problem+json` and does NOT include `application/json`, a
  failure envelope renders as a single RFC 9457 Problem object — the first
  error-severity issue, plus `detail` (same value as `message`) and
  `request_id` — with content type `application/problem+json`. Success and
  partial outcomes always render as the envelope (section 14.3 rule 5).

  Rendering is idempotent: a second `render/3` on the same connection is a
  no-op.
  """

  import Plug.Conn

  @vary "Accept, Accept-Language, Authorization"

  @doc """
  Send `envelope` on `conn`. Opts: `:location`, `:deprecation`, `:allow` (list of methods). Returns the
  sent conn; a second call on the same conn returns it unchanged.
  """
  @spec render(Plug.Conn.t(), NoizuApiCore.Envelope.t(), keyword) :: Plug.Conn.t()
  def render(conn, envelope, opts \\ [])

  def render(%{assigns: %{api_core_rendered: true}} = conn, _envelope, _opts), do: conn

  def render(conn, %NoizuApiCore.Envelope{} = envelope, opts) do
    locale = locale(envelope)
    request_id = request_id(envelope)

    if problem_negotiated?(conn) and to_string(envelope.outcome) == "failure" do
      render_problem(conn, envelope, opts, locale, request_id)
    else
      render_envelope(conn, envelope, opts, locale, request_id)
    end
  end

  # -- envelope path (sections 4, 9, 14) ----------------------------------

  defp render_envelope(conn, envelope, opts, locale, request_id) do
    scope = NoizuApiCore.Cache.scope(conn)
    envelope = apply_cache_meta(envelope, scope, opts)

    conn
    |> mark_rendered()
    |> put_resp_header("content-type", "application/json")
    |> put_resp_header("vary", vary(scope))
    |> maybe_header("content-language", locale)
    |> maybe_header("x-request-id", request_id)
    |> maybe_header("etag", etag(envelope))
    |> maybe_header("location", opts[:location])
    |> maybe_header("allow", allow(opts))
    |> maybe_header("retry-after", retry_after(envelope))
    |> maybe_header("deprecation", deprecation(envelope, opts))
    |> maybe_header("link", link(conn, envelope, opts))
    |> cdn_header(opts, scope)
    |> emit_stop(envelope.status, envelope)
    |> send_resp(envelope.status, Jason.encode!(envelope))
  end

  # Contract 0.4 section 7. meta.cache: cache_meta option, no_cache_meta
  # option (both with or without a scope), handler-set value, aggregate of the
  # scope's entries (needs a scope), else unchanged.
  defp apply_cache_meta(%{meta: %NoizuApiCore.Meta{} = meta} = envelope, scope, opts) do
    entries = if scope, do: NoizuApiCore.Cache.Scope.entries(scope), else: []

    cache =
      cond do
        Keyword.get(opts, :cache_meta) != nil ->
          Keyword.fetch!(opts, :cache_meta)

        Keyword.get(opts, :no_cache_meta) == true ->
          nil

        meta.cache != nil ->
          meta.cache

        entries != [] ->
          NoizuApiCore.Cache.aggregate(entries, vtags: scope.diagnostics.vtags)

        true ->
          meta.cache
      end

    %{envelope | meta: %{meta | cache: cache}}
  end

  defp apply_cache_meta(envelope, _scope, _opts), do: envelope

  defp vary(nil), do: @vary

  defp vary(scope) do
    extra =
      Enum.reject(scope.diagnostics.vary, fn name ->
        String.downcase(name) in Enum.map(String.split(@vary, ", "), &String.downcase/1)
      end)

    Enum.join([@vary | extra], ", ")
  end

  defp link(conn, %{pagination: %NoizuApiCore.Page{} = page}, opts) do
    case Keyword.get(opts, :link) do
      nil -> nil
      false -> nil
      true -> NoizuApiCore.Page.link_header(request_target(conn), page)
      base when is_binary(base) -> NoizuApiCore.Page.link_header(base, page)
    end
  end

  defp link(_conn, _envelope, _opts), do: nil

  defp request_target(%{query_string: ""} = conn), do: conn.request_path
  defp request_target(conn), do: conn.request_path <> "?" <> conn.query_string

  # `no_surrogate_keys: true` suppresses the header; an explicit `:vtags`
  # option wins over the scope's entries; otherwise a scope sends the union of
  # its entries' vtags (contract 0.4 section 7).
  defp cdn_header(conn, opts, scope) do
    suppressed = Keyword.get(opts, :no_surrogate_keys) == true

    vtags =
      cond do
        suppressed -> []
        scope == nil or Keyword.has_key?(opts, :vtags) -> Keyword.get(opts, :vtags, [])
        true -> scope_vtags(scope)
      end

    case NoizuApiCore.Cache.cdn_header(vtags, Keyword.get(opts, :cdn_header, :surrogate_key)) do
      nil -> conn
      {name, value} -> put_resp_header(conn, name, value)
    end
  end

  defp scope_vtags(scope) do
    scope
    |> NoizuApiCore.Cache.Scope.entries()
    |> Enum.flat_map(fn entry -> Map.get(entry, :vtags) || Map.get(entry, "vtags") || [] end)
  end

  # Contract 0.3 section 5. The render guard makes this fire at most once.
  defp emit_stop(conn, status, envelope) do
    case conn.assigns do
      %{api_core_request: req, api_core_started_at_native: started} ->
        duration = System.monotonic_time() - started

        :telemetry.execute(
          [:noizu_api_core, :request, :stop],
          %{duration: duration},
          %{
            request_id: req.id,
            parent_id: req.parent_id,
            trace_id: req.trace_id,
            method: conn.method,
            path: conn.request_path,
            received_at:
              case conn.assigns[:api_core_received_at] do
                %DateTime{} = at -> at |> DateTime.truncate(:millisecond) |> DateTime.to_iso8601()
                _ -> nil
              end,
            status: status,
            outcome: envelope && envelope.outcome,
            kind: envelope && envelope.kind,
            duration_ms: System.convert_time_unit(duration, :native, :millisecond),
            codes: if(envelope, do: issue_codes(envelope.issues), else: [])
          }
        )

      _ ->
        :ok
    end

    conn
  end

  defp issue_codes(issues) do
    for %{code: code} <- List.wrap(issues), do: code
  end

  @doc """
  Send a 304 Not Modified: no body, no content type, with `etag` (quoted),
  `x-request-id` (the request identity from `NoizuApiCore.Plug.Request`) and
  the same `vary` the envelope responses use. `etag` is the bare resource
  version or an already-quoted/weak ETag. Marks the conn rendered.
  """
  @spec not_modified(Plug.Conn.t(), String.t()) :: Plug.Conn.t()
  def not_modified(conn, etag) when is_binary(etag) do
    request_id =
      case conn.assigns do
        %{api_core_request: %{id: id}} when is_binary(id) -> id
        _ -> nil
      end

    conn
    |> mark_rendered()
    |> put_resp_header("etag", quote_etag(etag))
    |> put_resp_header("vary", @vary)
    |> maybe_header("x-request-id", request_id)
    |> emit_stop(304, %{outcome: :success, kind: nil, issues: []})
    |> send_resp(304, "")
  end

  defp quote_etag("W/" <> _ = etag), do: etag
  defp quote_etag("\"" <> _ = etag), do: etag
  defp quote_etag(version), do: "\"" <> version <> "\""

  defp allow(opts) do
    case Keyword.get(opts, :allow) do
      nil -> nil
      [] -> nil
      methods when is_list(methods) -> Enum.map_join(methods, ", ", &to_string/1)
      other -> to_string(other)
    end
  end

  # -- problem+json path (section 14.3) -----------------------------------

  defp render_problem(conn, envelope, opts, locale, request_id) do
    problem = first_error(envelope.issues)

    {conn, body} =
      case problem do
        nil ->
          # Section 14.3 rule 2 assumes an error-severity issue; a failure
          # without one falls back to the envelope rather than lying about
          # the content type.
          {put_resp_header(conn, "content-type", "application/json"), Jason.encode!(envelope)}

        problem ->
          body =
            problem
            |> Jason.encode!()
            |> Jason.decode!()
            |> Map.put("detail", problem.message)
            |> Map.put("request_id", request_id)
            |> Jason.encode!()

          {put_resp_header(conn, "content-type", "application/problem+json"), body}
      end

    conn
    |> mark_rendered()
    |> put_resp_header("vary", @vary)
    |> maybe_header("content-language", locale)
    |> maybe_header("x-request-id", request_id)
    |> maybe_header("allow", allow(opts))
    |> emit_stop(envelope.status, envelope)
    |> send_resp(envelope.status, body)
  end

  # Section 14.3 rule 1, with media-type parameters stripped before the
  # comparison: `application/json;charset=utf-8` counts as application/json.
  defp problem_negotiated?(conn) do
    types = media_types(accept(conn))

    "application/problem+json" in types and "application/json" not in types
  end

  defp accept(conn), do: conn |> get_req_header("accept") |> Enum.join(", ")

  defp media_types(accept) do
    accept
    |> String.split(",")
    |> Enum.map(fn media_type ->
      media_type |> String.split(";") |> hd() |> String.trim() |> String.downcase()
    end)
  end

  defp first_error(issues) do
    Enum.find(issues, fn
      %NoizuApiCore.Problem{severity: severity} -> to_string(severity) == "error"
      %{severity: severity} -> to_string(severity) == "error"
      _ -> false
    end)
  end

  # -- header helpers ------------------------------------------------------

  defp locale(%{meta: %{locale: locale}}) when is_binary(locale) and locale != "", do: locale
  defp locale(_envelope), do: nil

  defp request_id(%{meta: %{request: %{id: id}}}) when is_binary(id) and id != "", do: id
  defp request_id(_envelope), do: nil

  # Section 14: ETag is the resource version, in quotes, for responses
  # with one resource.
  defp etag(%{data: %NoizuApiCore.Resource{version: version}})
       when is_binary(version) and version != "",
       do: "\"" <> version <> "\""

  defp etag(_envelope), do: nil

  # Section 14: Retry-After comes from the first issue with retry_after_s.
  defp retry_after(%{issues: issues}) do
    Enum.find_value(List.wrap(issues), fn
      %{retry_after_s: s} when is_integer(s) -> Integer.to_string(s)
      _ -> nil
    end)
  end

  # Section 14: the deprecation date, from opts or a deprecation issue.
  defp deprecation(envelope, opts) do
    case Keyword.get(opts, :deprecation) do
      nil -> issue_deprecation_date(envelope)
      date -> to_header_value(date)
    end
  end

  defp issue_deprecation_date(%{issues: issues}) do
    List.wrap(issues)
    |> Enum.find(fn
      %{severity: severity} -> to_string(severity) == "deprecation"
      _ -> false
    end)
    |> case do
      nil -> nil
      issue -> arg_date(issue) && to_header_value(arg_date(issue))
    end
  end

  defp arg_date(issue) do
    case issue do
      %{args: %{"date" => date}} -> unwrap_arg(date)
      %{extra: %{"date" => _}} -> unwrap_arg(extra_date(issue))
      _ -> nil
    end
  end

  defp extra_date(issue) do
    case issue do
      %{extra: %{"date" => date}} -> date
      _ -> nil
    end
  end

  # Build.new_problem wraps scalar args in %NoizuApiCore.Arg{t:, v:}.
  defp unwrap_arg(%NoizuApiCore.Arg{v: v}), do: v
  defp unwrap_arg(v), do: v

  defp to_header_value(%Date{} = d), do: Date.to_iso8601(d)
  defp to_header_value(%DateTime{} = d), do: DateTime.to_iso8601(d)
  defp to_header_value(v) when is_binary(v), do: v
  defp to_header_value(v), do: to_string(v)

  defp maybe_header(conn, _name, nil), do: conn
  defp maybe_header(conn, name, value), do: put_resp_header(conn, name, value)

  defp mark_rendered(conn), do: assign(conn, :api_core_rendered, true)
end
