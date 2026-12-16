defmodule NoizuApiCore.Problem do
  @moduledoc """
  One error or warning object. It extends RFC 9457 with i18n fields
  (SPEC.md section 7, section 15 `Problem`).

  Optional members (`template`, `pointer`, `parameter`, `retry_after_s`,
  `index`) are omitted from the JSON when they are `nil`, the same way the
  TypeScript reference omits optional members. Unknown JSON members are kept
  in `extra` and re-encoded at the top level, so RFC 9457 extensions such as
  `detail` and `request_id` round-trip.
  """

  @enforce_keys [:type, :code, :category, :severity, :status, :title, :message, :args, :retryable]

  defstruct type: nil,
            code: nil,
            category: nil,
            severity: nil,
            status: nil,
            title: nil,
            message: nil,
            template: nil,
            args: %{},
            pointer: nil,
            parameter: nil,
            retryable: nil,
            retry_after_s: nil,
            index: nil,
            extra: %{}

  @type severity :: :error | :warning | :notice | :deprecation | :trace

  @type t :: %__MODULE__{
          type: String.t(),
          code: String.t(),
          category: String.t(),
          severity: severity() | String.t(),
          status: pos_integer(),
          title: String.t(),
          message: String.t(),
          template: String.t() | nil,
          args: %{optional(String.t()) => NoizuApiCore.Arg.t()},
          pointer: String.t() | nil,
          parameter: String.t() | nil,
          retryable: boolean(),
          retry_after_s: pos_integer() | nil,
          index: non_neg_integer() | nil,
          extra: %{optional(String.t()) => term}
        }

  @severities ~w(error warning notice deprecation trace)
  @json_keys ~w(type code category severity status title message template args pointer parameter retryable retry_after_s index)

  @doc "True if the value is a severity in the section 7.1 enum."
  @spec severity?(term) :: boolean()
  def severity?(s) when s in @severities, do: true
  def severity?(_), do: false

  @doc "Decode a Problem from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    {known, extra} = Map.split(json, @json_keys)

    %__MODULE__{
      type: known["type"],
      code: known["code"],
      category: known["category"],
      severity: atomize_severity(known["severity"]),
      status: known["status"],
      title: known["title"],
      message: known["message"],
      template: known["template"],
      args: decode_args(Map.get(known, "args", %{})),
      pointer: known["pointer"],
      parameter: known["parameter"],
      retryable: known["retryable"],
      retry_after_s: known["retry_after_s"],
      index: known["index"],
      extra: extra
    }
  end

  defp decode_args(args) when is_map(args),
    do: Map.new(args, fn {k, v} -> {k, NoizuApiCore.Arg.from_json(v)} end)

  defp decode_args(args), do: args

  defp atomize_severity(s) when s in @severities, do: String.to_atom(s)
  defp atomize_severity(s), do: s
end

defimpl Jason.Encoder, for: NoizuApiCore.Problem do
  def encode(%NoizuApiCore.Problem{} = problem, opts) do
    base =
      %{
        "type" => problem.type,
        "code" => problem.code,
        "category" => problem.category,
        "severity" => problem.severity,
        "status" => problem.status,
        "title" => problem.title,
        "message" => problem.message,
        "args" => problem.args,
        "retryable" => problem.retryable
      }

    optional =
      for {k, v} <- [
            {"template", problem.template},
            {"pointer", problem.pointer},
            {"parameter", problem.parameter},
            {"retry_after_s", problem.retry_after_s},
            {"index", problem.index}
          ],
          v != nil,
          into: %{},
          do: {k, v}

    base
    |> Map.merge(problem.extra)
    |> Map.merge(optional)
    |> Jason.Encoder.Map.encode(opts)
  end
end
