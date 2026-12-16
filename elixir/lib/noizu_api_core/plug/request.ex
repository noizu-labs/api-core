defmodule NoizuApiCore.Plug.Request do
  @moduledoc """
  Request identity and tracing at the system edge (SPEC.md section 12.2).

  Reads `X-Request-Id`, `X-Request-Reason`, `X-Request-Device`,
  `X-Request-Session` and `traceparent`, applies the section 12.2 procedure
  and the section 12.4 sanitation rules, and stores the result so
  `NoizuApiCore.Build` can fold it into `RequestMeta`:

      conn.assigns.api_core_request    #=> %{id:, parent_id:, trace_id:,
      #=>                                  reason:, device_id:, session_id:}
      conn.assigns.api_core_traceparent #=> "00-<32hex>-<16hex>-01"
      conn.assigns.api_core_received_at #=> DateTime (UTC) the request arrived
      conn.assigns.api_core_started_at  #=> System.monotonic_time(:millisecond)

  The last two feed `NoizuApiCore.Build.meta/2` (`received_at`, `duration_ms`).

  Also (contract 0.3): the identity is stored with `NoizuApiCore.Context.put/1`
  and `Logger.metadata/1` (`request_id`, `trace_id`, and `parent_id` when
  set), and the `[:noizu_api_core, :request, :start]` telemetry event fires.
  `NoizuApiCore.Plug.Render` fires the matching `:stop` event.

  Procedure (section 12.2):

    1. A trusted caller whose `X-Request-Id` matches the short-UUID format
       (12 base-62 characters) keeps the value as the request id.
    2. An untrusted caller's value becomes `parent_id`; a fresh id is
       generated (footnote 2: the caller controls its value, so it can never
       be the authority for the current request).
    3. No value means a generated id.
    4. A well-formed `traceparent` passes through; otherwise one is created
       (`:generate_traceparent`, default `true`).
    5. `X-Request-Reason` / `X-Request-Device` / `X-Request-Session` are
       stripped of control characters and limited to 128 characters
       (section 12.4).

  The response `X-Request-Id` header is registered via
  `Plug.Conn.register_before_send/2` so the header always carries the
  authority id for the *current* request, even if the response body comes
  from an HTTP cache (section 12.4 rule 1). The response `traceparent`
  header carries the same trace id (section A.2 rule 5, section 12.1).

  Options:

    * `:trusted` — `true`, `false` (default), or `{mod, fun, args}` /
      `fun(conn) -> boolean`.
    * `:generate_traceparent` — create one when absent or malformed
      (default `true`).
  """

  @behaviour Plug

  import Plug.Conn

  @id_length 12
  @id_alphabet "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
  @id_regex Regex.compile!("^[A-Za-z0-9]{#{@id_length}}$")
  @max_text 128
  @trace_id_length 32
  @span_id_length 16

  @impl true
  def init(opts), do: opts

  @impl true
  def call(conn, opts) do
    trusted = trusted?(conn, Keyword.get(opts, :trusted, false))
    generate_traceparent? = Keyword.get(opts, :generate_traceparent, true)

    {id, parent_id} = resolve_id(conn, trusted)
    {traceparent, trace_id} = resolve_traceparent(conn, generate_traceparent?)

    request = %{
      id: id,
      parent_id: parent_id,
      trace_id: trace_id,
      reason: sanitize(header(conn, "x-request-reason")),
      device_id: sanitize(header(conn, "x-request-device")),
      session_id: sanitize(header(conn, "x-request-session"))
    }

    received_at = DateTime.utc_now()
    publish_identity(request, traceparent)
    emit_start(conn, request, received_at)

    conn
    |> assign(:api_core_request, request)
    |> assign(:api_core_traceparent, traceparent)
    |> assign(:api_core_received_at, received_at)
    |> assign(:api_core_started_at, System.monotonic_time(:millisecond))
    |> assign(:api_core_started_at_native, System.monotonic_time())
    |> register_before_send(fn c ->
      c
      |> put_resp_header("x-request-id", id)
      |> then(fn c ->
        if traceparent, do: put_resp_header(c, "traceparent", traceparent), else: c
      end)
    end)
  end

  @doc "Generate a short UUID: #{@id_length} base-62 characters, crypto-strong."
  @spec generate_id() :: String.t()
  def generate_id do
    alphabet = :binary.bin_to_list(@id_alphabet)
    take_random(@id_length, alphabet, [])
  end

  @doc "Generate a traceparent: `00-<32 hex>-<16 hex>-01` (W3C Trace Context)."
  @spec generate_traceparent() :: String.t()
  def generate_traceparent do
    "00-" <> hex(@trace_id_length) <> "-" <> hex(@span_id_length) <> "-01"
  end

  @doc "True if the value matches the short UUID format (12 base-62 characters)."
  @spec valid_id?(term) :: boolean()
  def valid_id?(value) when is_binary(value), do: Regex.match?(@id_regex, value)
  def valid_id?(_), do: false

  # -- internals -----------------------------------------------------------

  # Contract 0.3 section 2.1: the identity is reachable without the conn.
  defp publish_identity(request, traceparent) do
    NoizuApiCore.Context.put(%{
      request_id: request.id,
      parent_id: request.parent_id,
      trace_id: request.trace_id,
      traceparent: traceparent
    })

    # A nil value removes the key, so a stale parent_id from an earlier
    # request on the same process never leaks into this one.
    Logger.metadata(
      request_id: request.id,
      parent_id: request.parent_id,
      trace_id: request.trace_id
    )
  end

  # Contract 0.3 section 5: [:noizu_api_core, :request, :start].
  defp emit_start(conn, request, received_at) do
    :telemetry.execute(
      [:noizu_api_core, :request, :start],
      %{system_time: System.system_time()},
      %{
        request_id: request.id,
        parent_id: request.parent_id,
        trace_id: request.trace_id,
        method: conn.method,
        path: conn.request_path,
        received_at: received_at |> DateTime.truncate(:millisecond) |> DateTime.to_iso8601()
      }
    )
  end

  defp resolve_id(conn, trusted) do
    case header(conn, "x-request-id") do
      nil ->
        {generate_id(), nil}

      value ->
        cond do
          valid_id?(value) and trusted -> {value, nil}
          valid_id?(value) -> {generate_id(), value}
          # Malformed: never becomes parent_id — footnote 2 says validate
          # the format before writing it to logs.
          true -> {generate_id(), nil}
        end
    end
  end

  defp resolve_traceparent(conn, generate?) do
    case parse_traceparent(header(conn, "traceparent")) do
      # Lenient input (any hex case), W3C-strict output (lowercase).
      {tp, trace_id} ->
        {String.downcase(tp), String.downcase(trace_id)}

      nil when generate? ->
        tp = generate_traceparent()
        {tp, trace_id_of(tp)}

      nil ->
        {nil, nil}
    end
  end

  @doc false
  def parse_traceparent(nil), do: nil

  def parse_traceparent(tp) when is_binary(tp) do
    case String.split(tp, "-") do
      [version, trace_id, span_id, flags] ->
        valid? =
          hex_size?(version, 2) and version != "ff" and
            hex_size?(trace_id, @trace_id_length) and
            hex_size?(span_id, @span_id_length) and
            hex_size?(flags, 2)

        if valid?, do: {tp, trace_id}, else: nil

      _ ->
        nil
    end
  end

  defp trace_id_of(tp), do: tp |> String.split("-") |> Enum.at(1)

  defp hex_size?(s, n) when is_binary(s),
    do: byte_size(s) == n and Regex.match?(~r/^[0-9a-fA-F]+$/, s)

  defp hex_size?(_, _), do: false

  defp take_random(0, _alphabet, acc),
    do: acc |> :lists.reverse() |> Enum.take(@id_length) |> List.to_string()

  # Reject bytes that would bias base-62 selection: 256 rem 62 = 8,
  # so only bytes < 248 are uniform.
  defp take_random(remaining, alphabet, acc) when remaining > 0 and length(acc) < @id_length do
    ceiling = 256 - rem(256, length(alphabet))

    acc =
      :crypto.strong_rand_bytes(remaining * 2)
      |> :binary.bin_to_list()
      |> Enum.reduce(acc, fn byte, acc ->
        if byte < ceiling, do: [Enum.at(alphabet, rem(byte, length(alphabet))) | acc], else: acc
      end)

    take_random(@id_length - length(acc), alphabet, acc)
  end

  defp take_random(_remaining, _alphabet, acc),
    do: acc |> :lists.reverse() |> Enum.take(@id_length) |> List.to_string()

  defp hex(n) do
    n
    |> div(2)
    |> :crypto.strong_rand_bytes()
    |> Base.encode16(case: :lower)
  end

  defp trusted?(_conn, true), do: true
  defp trusted?(_conn, false), do: false
  defp trusted?(_conn, nil), do: false
  defp trusted?(conn, fun) when is_function(fun, 1), do: !!fun.(conn)
  defp trusted?(conn, {mod, fun, args}), do: !!apply(mod, fun, [conn | List.wrap(args)])

  defp header(conn, name) do
    case get_req_header(conn, name) do
      [value | _] -> value
      [] -> nil
    end
  end

  # Section 12.4: strip control characters, limit to 128 characters.
  defp sanitize(nil), do: nil

  defp sanitize(value) do
    cleaned =
      value
      |> String.graphemes()
      |> Enum.reject(&control?/1)
      |> Enum.join()
      |> String.trim()

    case String.slice(cleaned, 0, @max_text) do
      "" -> nil
      sliced -> sliced
    end
  end

  defp control?(g) do
    cp = String.to_charlist(g) |> hd()
    cp in 0x00..0x1F or cp in 0x7F..0x9F
  end
end
