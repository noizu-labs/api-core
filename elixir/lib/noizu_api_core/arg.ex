defmodule NoizuApiCore.Arg do
  @moduledoc """
  One template arg value (SPEC.md section 7.4, section 15 `Arg`).

  `t: nil` is a raw value: it encodes as the value itself. Any other `t` marks
  a typed value: it encodes as `{"t": ..., "v": ...}` so the client can format
  it for its locale. A binary `v` that starts with `"ref."` is a RefString
  (SPEC.md section 5.1).

  `from_json/1` accepts both shapes and always returns a struct, so a decoded
  envelope has one arg shape everywhere.
  """

  defstruct [:t, :v]

  @type arg_type :: :datetime | :date | :money | :plural | :ref | :redacted

  @type t :: %__MODULE__{t: arg_type() | String.t() | nil, v: term}

  @t_types ~w(datetime date money plural ref redacted)

  @doc "True if the value is a RefString (`ref.` prefix, SPEC.md section 5.1)."
  @spec ref_string?(term) :: boolean()
  def ref_string?(v), do: is_binary(v) and String.starts_with?(v, "ref.")

  @doc "Decode one arg from JSON: a raw value or a `%{\"t\" => ..., \"v\" => ...}` map."
  @spec from_json(term) :: t()
  def from_json(%{"t" => t, "v" => v}) when is_binary(t),
    do: %__MODULE__{t: atomize_t(t), v: v}

  def from_json(v), do: %__MODULE__{t: nil, v: v}

  defp atomize_t(t) when t in @t_types, do: String.to_atom(t)
  defp atomize_t(t), do: t
end

defimpl Jason.Encoder, for: NoizuApiCore.Arg do
  def encode(%NoizuApiCore.Arg{t: nil, v: v}, opts), do: Jason.Encoder.encode(v, opts)

  def encode(%NoizuApiCore.Arg{t: t, v: v}, opts) do
    Jason.Encoder.Map.encode(%{"t" => to_string(t), "v" => v}, opts)
  end
end
