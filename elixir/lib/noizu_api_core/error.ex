defmodule NoizuApiCore.Error do
  @moduledoc """
  An exception that carries a catalog `NoizuApiCore.Problem` (contract 0.3
  section 3.2).

      raise NoizuApiCore.Error, "not_found.resource"
      raise NoizuApiCore.Error, code: "conflict.duplicate", message: "Email taken", pointer: "/email"

  `to_problem/1` turns an error value into a Problem and is what
  `NoizuApiCore.FallbackController` uses. Anything it does not recognise
  becomes `internal.error` with a fixed message: the term is never
  inspected into the output, because it can leak internals.
  """

  alias NoizuApiCore.{Build, Codes, Problem}

  defexception [:problem, :message]

  @type t :: %__MODULE__{problem: Problem.t(), message: String.t()}

  @internal_message "An internal error occurred"

  @impl true
  def exception(%Problem{} = problem), do: %__MODULE__{problem: problem, message: problem.message}
  def exception(code) when is_binary(code), do: exception(code: code)

  def exception(opts) when is_list(opts) do
    {code, opts} = Keyword.pop!(opts, :code)
    new(code, opts)
  end

  @doc """
  Build the exception from a catalog code. opts are the `Build.new_problem/2`
  opts; `:message` defaults to the catalog title.
  """
  @spec new(String.t(), keyword) :: t()
  def new(code, opts \\ []) when is_binary(code) do
    entry = Codes.get(code) || raise ArgumentError, "unknown problem code: #{inspect(code)}"
    problem = Build.new_problem(code, Keyword.put_new(opts, :message, entry.title))
    %__MODULE__{problem: problem, message: problem.message}
  end

  @doc """
  The Problem for an error value: this exception, a `Problem`, a catalog code
  string, `:not_found` (`not_found.resource`), or anything else
  (`internal.error`).
  """
  @spec to_problem(term) :: Problem.t()
  def to_problem(%__MODULE__{problem: problem}), do: problem
  def to_problem(%Problem{} = problem), do: problem
  def to_problem(:not_found), do: from_code("not_found.resource")

  def to_problem(code) when is_binary(code) do
    if Codes.get(code), do: from_code(code), else: internal()
  end

  def to_problem(_other), do: internal()

  defp from_code(code), do: new(code).problem

  defp internal, do: Build.new_problem("internal.error", message: @internal_message)
end
