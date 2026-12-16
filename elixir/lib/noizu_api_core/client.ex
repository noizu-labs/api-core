defmodule NoizuApiCore.Client do
  @moduledoc """
  Outbound request-ID propagation and typed response decoding (contract 0.3
  sections 2.2 and 2.3).

  ## Propagation

  `propagation_headers/0,1` return the two headers an outbound call carries
  while a request identity is in context:

      [{"x-request-id", "<our request_id>"},
       {"traceparent", "00-<same trace_id>-<new span id>-<same flags>"}]

  The identity comes from `NoizuApiCore.Context` (set by
  `NoizuApiCore.Plug.Request`) or is passed explicitly as a map with
  `:request_id` (or `:id`), `:trace_id` and optionally `:traceparent`.
  Nothing else is forwarded. Without an identity the list is empty.

  `attach/1` adds a request step to a `Req.Request` that applies those
  headers without overwriting headers the caller already set. `req` is an
  optional dependency: this module compiles without it and `attach/1` raises
  when it is missing.

  ## Decoding

  `decode/3` turns `(status, headers, body)` into a `NoizuApiCore.Envelope`.
  An `application/problem+json` body becomes a failure envelope carrying the
  problem.
  """

  alias NoizuApiCore.{Envelope, Meta, Problem, RequestMeta}

  @type identity :: map

  @doc "Propagation headers for the identity in the process context."
  @spec propagation_headers() :: [{String.t(), String.t()}]
  def propagation_headers, do: propagation_headers(NoizuApiCore.Context.get())

  @doc "Propagation headers for an explicit identity (`nil` ⇒ `[]`)."
  @spec propagation_headers(identity | nil) :: [{String.t(), String.t()}]
  def propagation_headers(nil), do: []

  def propagation_headers(%{} = identity) do
    request_id = Map.get(identity, :request_id) || Map.get(identity, :id)
    trace_id = Map.get(identity, :trace_id)

    id_header = if is_binary(request_id), do: [{"x-request-id", request_id}], else: []

    trace_header =
      if is_binary(trace_id) and trace_id != "" do
        [{"traceparent", "00-" <> trace_id <> "-" <> span_id() <> "-" <> flags(identity)}]
      else
        []
      end

    id_header ++ trace_header
  end

  defp flags(identity) do
    with tp when is_binary(tp) <- Map.get(identity, :traceparent),
         [_v, _t, _s, flags] <- String.split(tp, "-"),
         true <- Regex.match?(~r/\A[0-9a-fA-F]{2}\z/, flags) do
      String.downcase(flags)
    else
      _ -> "01"
    end
  end

  defp span_id, do: 8 |> :crypto.strong_rand_bytes() |> Base.encode16(case: :lower)

  if Code.ensure_loaded?(Req.Request) do
    @doc """
    Add the propagation step to a `Req.Request`. Headers already on the
    request are never overwritten.
    """
    @spec attach(Req.Request.t()) :: Req.Request.t()
    def attach(%Req.Request{} = req) do
      Req.Request.prepend_request_steps(req, noizu_api_core_propagate: &propagate_step/1)
    end

    @doc false
    def propagate_step(%Req.Request{} = req) do
      Enum.reduce(propagation_headers(), req, fn {name, value}, req ->
        case Req.Request.get_header(req, name) do
          [] -> Req.Request.put_header(req, name, value)
          _ -> req
        end
      end)
    end
  else
    @doc "Needs the optional `:req` dependency; raises when it is not installed."
    @spec attach(term) :: no_return()
    def attach(_req) do
      raise "NoizuApiCore.Client.attach/1 needs the optional :req dependency ({:req, \"~> 0.5\"})"
    end
  end

  @doc """
  Decode a response into an envelope.

  `headers` is a list of `{name, value}` pairs or a map (Req style, values
  may be lists); names are matched case-insensitively. `body` is the raw JSON
  binary or an already-decoded map.

  Returns `{:ok, %Envelope{}}` or `{:error, reason}` with `reason` one of
  `:invalid_json`, `:not_an_envelope`, `:not_a_problem`.

  A `Content-Type` of `application/problem+json` yields a failure envelope:
  `outcome: :failure`, `status` from the problem (else the HTTP status),
  `issues: [problem]`, `data: nil`.
  """
  @spec decode(pos_integer(), list | map, binary | map) :: {:ok, Envelope.t()} | {:error, atom}
  def decode(status, headers, body) do
    with {:ok, json} <- to_json(body) do
      if problem_content_type?(header(headers, "content-type")) do
        decode_problem(status, headers, json)
      else
        decode_envelope(json)
      end
    end
  end

  defp to_json(body) when is_binary(body) do
    case Jason.decode(body) do
      {:ok, json} -> {:ok, json}
      {:error, _} -> {:error, :invalid_json}
    end
  end

  defp to_json(%{} = json), do: {:ok, json}
  defp to_json(_), do: {:error, :invalid_json}

  defp decode_envelope(%{"outcome" => _, "status" => _, "meta" => _} = json),
    do: {:ok, Envelope.from_json(json)}

  defp decode_envelope(_), do: {:error, :not_an_envelope}

  defp decode_problem(http_status, headers, %{"code" => code} = json) when is_binary(code) do
    problem = Problem.from_json(Map.drop(json, ["detail", "request_id"]))
    problem = %{problem | status: problem.status || http_status}

    meta = %Meta{
      request: %RequestMeta{
        id: json["request_id"] || header(headers, "x-request-id"),
        received_at: nil,
        duration_ms: nil
      },
      cache: nil,
      api_version: nil,
      locale: header(headers, "content-language")
    }

    {:ok,
     %Envelope{
       outcome: :failure,
       status: problem.status,
       kind: "error",
       data: nil,
       pagination: nil,
       issues: [problem],
       meta: meta
     }}
  end

  defp decode_problem(_status, _headers, _json), do: {:error, :not_a_problem}

  defp problem_content_type?(nil), do: false

  defp problem_content_type?(value) do
    value |> String.split(";") |> hd() |> String.trim() |> String.downcase() ==
      "application/problem+json"
  end

  defp header(headers, name) when is_map(headers), do: headers |> Map.to_list() |> header(name)

  defp header(headers, name) when is_list(headers) do
    Enum.find_value(headers, fn {k, v} ->
      if String.downcase(to_string(k)) == name, do: v |> List.wrap() |> List.first()
    end)
  end

  defp header(_headers, _name), do: nil
end
