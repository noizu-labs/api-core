if Code.ensure_loaded?(Ecto.Changeset) do
  defmodule NoizuApiCore.Changeset do
    @moduledoc """
    Ecto changeset errors as field issues (contract 0.3 section 3.3). Compiled
    only when the optional `:ecto` dependency is present.

    `to_issues/1` walks the changeset and its nested embed/assoc changesets;
    each error becomes a `NoizuApiCore.Problem` with a JSON pointer such as
    `/name`, `/address/city` or `/items/2/sku` (list positions are the
    index in the changeset's list of nested changesets). The error text from
    Ecto is never copied; the message is rendered from the catalog template.

    | Ecto | code |
    | --- | --- |
    | `validate_required` | `validation.required` |
    | `validate_length` max / min | `validation.too_long` / `validation.too_short` |
    | `validate_format` | `validation.format` |
    | `validate_number` | `validation.out_of_range` |
    | `unique_constraint` | `conflict.duplicate` |
    | anything else (length `:is`, inclusion, exclusion, subset, cast, acceptance, confirmation, other constraints) | `validation.invalid` |
    """

    alias NoizuApiCore.{Build, Issue}

    @doc "All issues of `changeset`, in field order, nested changesets included."
    @spec to_issues(Ecto.Changeset.t()) :: [NoizuApiCore.Problem.t()]
    def to_issues(%Ecto.Changeset{} = changeset), do: walk(changeset, [])

    @doc """
    A failure envelope for `changeset`. opts: `:meta` (required), `:kind`
    (default `"error"`), `:status` (default: the first issue's status).
    """
    @spec failure(Ecto.Changeset.t(), keyword) :: NoizuApiCore.Envelope.t()
    def failure(%Ecto.Changeset{} = changeset, opts) do
      build_opts =
        opts |> Keyword.take([:meta, :status]) |> Keyword.put(:issues, to_issues(changeset))

      Build.failure(Keyword.get(opts, :kind, "error"), nil, build_opts)
    end

    defp walk(%Ecto.Changeset{} = cs, path) do
      own =
        for {field, {_msg, opts}} <- Enum.reverse(cs.errors) do
          issue(path ++ [to_string(field)], opts)
        end

      nested =
        cs.changes
        |> Enum.sort_by(fn {field, _} -> to_string(field) end)
        |> Enum.flat_map(fn
          {field, %Ecto.Changeset{} = child} ->
            walk(child, path ++ [to_string(field)])

          {field, [%Ecto.Changeset{} | _] = children} ->
            children
            |> Enum.with_index()
            |> Enum.flat_map(fn {child, i} ->
              walk(child, path ++ [to_string(field), Integer.to_string(i)])
            end)

          _ ->
            []
        end)

      own ++ nested
    end

    defp issue(path, opts) do
      pointer = "/" <> Enum.map_join(path, "/", &Issue.escape_token/1)
      {code, args} = classify(opts)
      Issue.field_issue(pointer, code, args)
    end

    defp classify(opts) do
      case {Keyword.get(opts, :validation), Keyword.get(opts, :constraint)} do
        {:required, _} -> {"validation.required", %{}}
        {:length, _} -> length_code(opts)
        {:format, _} -> {"validation.format", %{}}
        {:number, _} -> {"validation.out_of_range", %{}}
        {nil, :unique} -> {"conflict.duplicate", %{}}
        _ -> {"validation.invalid", %{}}
      end
    end

    defp length_code(opts) do
      case Keyword.get(opts, :kind) do
        :max -> {"validation.too_long", %{"max" => Keyword.get(opts, :count)}}
        :min -> {"validation.too_short", %{"min" => Keyword.get(opts, :count)}}
        _ -> {"validation.invalid", %{}}
      end
    end
  end
end
