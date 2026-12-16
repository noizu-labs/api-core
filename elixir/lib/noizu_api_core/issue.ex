defmodule NoizuApiCore.Issue do
  @moduledoc """
  Field-level validation issues (contract 0.3 section 3.3).

  `field_issue/3` builds a `NoizuApiCore.Problem` for one field: the JSON
  pointer goes to `pointer`, `args.field` defaults to the last pointer
  segment, and `message` is rendered from the catalog template the way a
  client would render it (`{name}` and `{name, number}` placeholders).
  """

  alias NoizuApiCore.{Build, Codes, Problem}

  @doc """
  A field issue. `args` is a map of extra template args (`"max"`, `"min"`,
  ...); `"field"` is added from the last pointer segment unless given.
  """
  @spec field_issue(String.t(), String.t(), map | keyword) :: Problem.t()
  def field_issue(pointer, code, args \\ %{}) when is_binary(pointer) and is_binary(code) do
    args = args |> Map.new(fn {k, v} -> {to_string(k), v} end)
    args = Map.put_new(args, "field", last_segment(pointer))

    Build.new_problem(code, message: message(code, args), args: args, pointer: pointer)
  end

  @doc "The last segment of a JSON pointer, with `~1` and `~0` unescaped."
  @spec last_segment(String.t()) :: String.t()
  def last_segment(pointer) do
    pointer
    |> String.split("/")
    |> List.last()
    |> String.replace("~1", "/")
    |> String.replace("~0", "~")
  end

  @doc "Escape one reference token for a JSON pointer (RFC 6901)."
  @spec escape_token(String.t() | atom | integer) :: String.t()
  def escape_token(token) do
    token |> to_string() |> String.replace("~", "~0") |> String.replace("/", "~1")
  end

  @doc "Render the catalog template for `code` with `args`; fall back to a plain sentence."
  @spec message(String.t(), map) :: String.t()
  def message(code, args) do
    case Codes.get(code) do
      %{template: template} when is_binary(template) -> render(template, args)
      %{title: title} -> default_message(code, args, title)
      _ -> default_message(code, args, code)
    end
  end

  defp default_message("validation.required", %{"field" => field}, _title),
    do: "#{field} is required"

  defp default_message(_code, _args, title), do: title

  # ICU subset: {name} and {name, number}.
  defp render(template, args) do
    Regex.replace(~r/\{\s*(\w+)\s*(?:,\s*number\s*)?\}/, template, fn whole, name ->
      case Map.fetch(args, name) do
        {:ok, v} -> to_string(v)
        :error -> whole
      end
    end)
  end
end
