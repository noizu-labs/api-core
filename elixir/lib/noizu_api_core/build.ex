defmodule NoizuApiCore.Build do
  @moduledoc """
  Envelope and problem builders (SPEC.md sections 4, 6, 7 and 10).

  Builders always set every envelope field, so the result has all seven
  top-level fields (section 3 rule 2). `failure/3` enforces `data: nil`
  (section 6). `batch/2` applies the section 10.2 outcome rollup and appends
  the `batch.partial_failure` problem on a partial batch (section 10.3).
  """

  alias NoizuApiCore.{Arg, Codes, Envelope, Problem}

  @doc "The envelope kind for one resource, a list or a batch (section 5.2)."
  @spec kind_for(:one | :list | :batch, String.t()) :: String.t()
  def kind_for(:one, kind), do: kind
  def kind_for(:list, kind), do: "list<#{kind}>"
  def kind_for(:batch, kind), do: "batch<#{kind}>"

  @doc """
  A success envelope for one resource (GET one, POST create, PUT, PATCH).
  opts: `:status` (default 200; e.g. 201 for create).
  """
  @spec one(String.t(), term, NoizuApiCore.Meta.t(), keyword) :: Envelope.t()
  def one(kind, data, meta, opts \\ []),
    do: envelope(:success, Keyword.get(opts, :status, 200), kind, data, nil, [], meta)

  @doc """
  An empty success envelope (DELETE): status 200, kind `"empty"`, `data` and
  `pagination` null, no issues.
  """
  @spec empty(NoizuApiCore.Meta.t()) :: Envelope.t()
  def empty(meta), do: envelope(:success, 200, "empty", nil, nil, [], meta)

  @doc """
  Build the full `NoizuApiCore.Meta` from the request identity recorded by
  `NoizuApiCore.Plug.Request`: `request.{id, parent_id, trace_id, reason,
  device_id, session_id}`, `received_at` (RFC 3339 UTC), `duration_ms`
  (computed now) and `cache: nil`.

  opts: `:api_version` (required), `:locale` (default `"en"`).
  """
  @spec meta(Plug.Conn.t(), keyword) :: NoizuApiCore.Meta.t()
  def meta(%Plug.Conn{} = conn, opts) do
    api_version = Keyword.fetch!(opts, :api_version)
    req = Map.get(conn.assigns, :api_core_request) || %{}
    started = Map.get(conn.assigns, :api_core_started_at) || System.monotonic_time(:millisecond)
    received = Map.get(conn.assigns, :api_core_received_at) || DateTime.utc_now()

    %NoizuApiCore.Meta{
      request: %NoizuApiCore.RequestMeta{
        id: Map.get(req, :id),
        parent_id: Map.get(req, :parent_id),
        trace_id: Map.get(req, :trace_id),
        reason: Map.get(req, :reason),
        device_id: Map.get(req, :device_id),
        session_id: Map.get(req, :session_id),
        received_at: received |> DateTime.truncate(:millisecond) |> DateTime.to_iso8601(),
        duration_ms: max(System.monotonic_time(:millisecond) - started, 0)
      },
      cache: nil,
      api_version: api_version,
      locale: Keyword.get(opts, :locale, "en")
    }
  end

  @doc """
  A success list envelope. opts: `:pagination` and `:meta` (both required),
  `:issues` (default `[]`). `kind` may be bare (`"user"`, wrapped to
  `"list<user>"`) or already wrapped (`"list<user>"`, passed through).
  """
  @spec list(String.t(), term, keyword) :: Envelope.t()
  def list(kind, data, opts) do
    envelope(
      :success,
      200,
      wrap_kind(:list, kind),
      data,
      Keyword.get(opts, :pagination),
      Keyword.get(opts, :issues, []),
      Keyword.fetch!(opts, :meta)
    )
  end

  @doc """
  A batch envelope. Applies the section 10.2 rollup. The kind is, in order:
  the explicit `:kind` opt (bare or wrapped, wrapped to `batch<kind>`), else
  `batch<k>` from all items whose `data` is non-nil (distinct kinds, sorted, comma-joined, e.g. `batch<car,user>`), else `batch<any>`.
  """
  @spec batch([term], NoizuApiCore.Meta.t(), keyword) :: Envelope.t()
  def batch(items, meta, opts \\ []) do
    rollup = from_batch(items)

    kind =
      case Keyword.get(opts, :kind) do
        nil -> batch_kind(items)
        explicit -> wrap_kind(:batch, explicit)
      end

    envelope(rollup.outcome, rollup.status, kind, items, nil, rollup.issues, meta)
  end

  @doc "A success envelope (the generic form of `one/4`). opts: `:status` (default 200)."
  @spec success(String.t(), term, NoizuApiCore.Meta.t(), keyword) :: Envelope.t()
  def success(kind, data, meta, opts \\ []), do: one(kind, data, meta, opts)

  @doc "A partial envelope. opts: `:meta` (required), `:issues` (default `[]`), `:pagination`, `:status` (default 200)."
  @spec partial(String.t(), term, keyword) :: Envelope.t()
  def partial(kind, data, opts) do
    envelope(
      :partial,
      Keyword.get(opts, :status, 200),
      kind,
      data,
      Keyword.get(opts, :pagination),
      Keyword.get(opts, :issues, []),
      Keyword.fetch!(opts, :meta)
    )
  end

  @doc """
  A failure envelope. `data` must be `nil` — SPEC.md section 6 — and a
  violation raises `ArgumentError`. opts: `:meta` (required), `:issues`
  (default `[]`), `:status` (default: the first error-severity issue's
  status, else 500).
  """
  @spec failure(String.t(), nil | term, keyword) :: Envelope.t()
  def failure(_kind, data, _opts) when not is_nil(data) do
    raise ArgumentError, "a failure envelope must carry data: nil (SPEC.md section 6)"
  end

  def failure(kind, nil, opts) do
    envelope(
      :failure,
      Keyword.get_lazy(opts, :status, fn -> issues_status(Keyword.get(opts, :issues, [])) end),
      kind,
      nil,
      nil,
      Keyword.get(opts, :issues, []),
      Keyword.fetch!(opts, :meta)
    )
  end

  @doc """
  The section 10.2 rollup for batch items:
  `%{outcome: outcome, status: status, issues: issues}`. A partial batch gets
  one `batch.partial_failure` problem with `%{"failed" => n, "total" => t}`
  args (section 10.3 rule 1). An all-failed batch gets the shared item status,
  or 422 when the statuses differ.
  """
  @spec from_batch([term]) :: %{
          outcome: Envelope.outcome(),
          status: pos_integer(),
          issues: [Problem.t()]
        }
  def from_batch([]), do: %{outcome: :success, status: 200, issues: []}

  def from_batch(items) do
    total = length(items)
    failed = Enum.count(items, &batch_item_failed?/1)

    cond do
      failed == 0 ->
        %{outcome: :success, status: 200, issues: []}

      failed == total ->
        %{outcome: :failure, status: shared_failure_status(items), issues: []}

      true ->
        %{outcome: :partial, status: 200, issues: [partial_failure_problem(failed, total)]}
    end
  end

  @doc """
  Build a Problem from a catalog code. Category, status, retryable, title and
  template default from `NoizuApiCore.Codes`; `:message` is required. An
  unknown code raises `ArgumentError`.
  """
  @spec new_problem(String.t(), keyword) :: Problem.t()
  def new_problem(code, opts \\ []) when is_binary(code) do
    entry =
      Codes.get(code) ||
        raise ArgumentError,
              "unknown problem code: #{inspect(code)} (add it to catalog/codes.json)"

    %Problem{
      type: code,
      code: code,
      category: entry.category,
      severity: Keyword.get(opts, :severity, :error),
      status: Keyword.get(opts, :status, entry.default_status),
      title: Keyword.get(opts, :title, entry.title),
      message: Keyword.fetch!(opts, :message),
      template: Keyword.get(opts, :template, entry.template),
      args: normalize_args(Keyword.get(opts, :args, %{})),
      pointer: Keyword.get(opts, :pointer),
      parameter: Keyword.get(opts, :parameter),
      retryable: Keyword.get(opts, :retryable, entry.retryable == true),
      retry_after_s: Keyword.get(opts, :retry_after_s),
      index: Keyword.get(opts, :index)
    }
  end

  defp batch_item_failed?(%{outcome: outcome}), do: outcome in [:failure, "failure"]
  defp batch_item_failed?(_), do: false

  defp shared_failure_status(items) do
    case items |> Enum.map(& &1.status) |> Enum.uniq() do
      [status] -> status
      _ -> 422
    end
  end

  defp partial_failure_problem(failed, total) do
    new_problem("batch.partial_failure",
      message: "#{failed} of #{total} items failed",
      args: %{"failed" => failed, "total" => total}
    )
  end

  defp batch_kind(items) do
    kinds =
      items
      |> Enum.flat_map(fn
        %{data: %{kind: kind}} when is_binary(kind) -> [kind]
        _ -> []
      end)
      |> Enum.uniq()
      |> Enum.sort()

    case kinds do
      [] -> "batch<any>"
      _ -> "batch<#{Enum.join(kinds, ",")}>"
    end
  end

  defp wrap_kind(wrapper, kind) do
    if Regex.match?(~r/^(list|batch)<.+>$/, kind), do: kind, else: kind_for(wrapper, kind)
  end

  defp issues_status(issues) do
    Enum.find_value(List.wrap(issues), 500, fn
      %{severity: severity, status: status} when is_integer(status) ->
        if to_string(severity) == "error", do: status

      _ ->
        nil
    end)
  end

  defp normalize_args(args) when is_map(args) do
    Map.new(args, fn
      {k, %Arg{} = v} -> {to_string(k), v}
      {k, v} -> {to_string(k), Arg.from_json(v)}
    end)
  end

  defp envelope(outcome, status, kind, data, pagination, issues, meta) do
    %Envelope{
      outcome: outcome,
      status: status,
      kind: kind,
      data: data,
      pagination: pagination,
      issues: issues,
      meta: meta
    }
  end
end
