defmodule NoizuApiCore.Validate do
  @moduledoc """
  Envelope validation (SPEC.md sections 3, 4, 6, 7.1 and 7.5).

  `validate/1` takes a raw string-keyed JSON map or a
  `NoizuApiCore.Envelope` struct and returns:

  - `{:ok, value}` — the envelope satisfies the checked rules.
  - `{:error, findings}` — each finding is
    `%{rule: atom, section: String.t(), message: String.t()}` naming the
    violated rule and the SPEC.md section it comes from.

  Rules checked:

  - section 4: all seven top-level fields present.
  - section 6: outcome/status consistency; failure data is `null` and carries
    at least one `error` issue; partial carries at least one `error` issue;
    success carries no `error` issue. (Batch failure envelopes are exempt
    from the data-null and error-issue rules: section 10.2 keeps the item
    results in `data` and names no top-level problem.)
  - section 7.1: issue severities in the enum.
  - section 3.5: timestamps in RFC 3339 UTC shape.
  - section 3.7: `snake_case` resource field names.
  - section 7.5: a documented PII heuristic — email-like raw strings in
    `message`, `template` or raw `args` values are flagged.
  """

  alias NoizuApiCore.Envelope

  @envelope_fields ~w(outcome status kind data pagination issues meta)
  @severities ~w(error warning notice deprecation trace)
  @outcomes ~w(success partial failure)
  @rfc3339_utc ~r/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/
  @snake_case ~r/^_?[a-z][a-z0-9_]*$/
  @email ~r/[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}/

  @doc "Validate an envelope. Accepts a raw string-keyed map or an Envelope struct."
  @spec validate(%{optional(String.t()) => term} | Envelope.t()) ::
          {:ok, term} | {:error, [%{rule: atom, section: String.t(), message: String.t()}]}
  def validate(%Envelope{} = envelope) do
    envelope
    |> Jason.encode!()
    |> Jason.decode!()
    |> validate()
  end

  def validate(%{} = map) do
    findings =
      []
      |> check_required_fields(map)
      |> check_outcome_status(map)
      |> check_outcome_data_and_issues(map)
      |> check_severities(map)
      |> check_timestamps(map)
      |> check_snake_case(map)
      |> check_pii(map)

    if findings == [], do: {:ok, map}, else: {:error, findings}
  end

  def validate(_other) do
    {:error, [finding(:not_an_object, "4", "the envelope must be a JSON object")]}
  end

  defp check_required_fields(findings, map) do
    missing = Enum.reject(@envelope_fields, &Map.has_key?(map, &1))

    case missing do
      [] ->
        findings

      _ ->
        [
          finding(
            :required_fields,
            "4",
            "missing top-level field(s): #{Enum.join(missing, ", ")} (section 3 rule 2: always include all top-level fields)"
          )
          | findings
        ]
    end
  end

  defp check_outcome_status(findings, map) do
    outcome = map["outcome"]
    status = map["status"]

    if is_binary(outcome) and outcome in @outcomes and is_integer(status) do
      ok? =
        case outcome do
          "success" -> status in 200..299 or status == 304
          "partial" -> status == 200
          "failure" -> status in 400..599
        end

      if ok? do
        findings
      else
        [
          finding(
            :outcome_status,
            "6",
            "outcome #{inspect(outcome)} with status #{status} contradicts the section 6 outcome/status table"
          )
          | findings
        ]
      end
    else
      findings
    end
  end

  defp check_outcome_data_and_issues(findings, map) do
    outcome = map["outcome"]
    kind = map["kind"]
    batch? = is_binary(kind) and String.starts_with?(kind, "batch<")

    findings =
      if outcome == "failure" and not batch? and not is_nil(Map.get(map, "data")) do
        [
          finding(
            :failure_data_null,
            "4.1",
            "a failure envelope must carry data: null (section 4.1)"
          )
          | findings
        ]
      else
        findings
      end

    findings =
      if needs_error_issue?(outcome, batch?) and not has_error_issue?(map) do
        [
          finding(
            :missing_error_issue,
            "6",
            "outcome #{inspect(outcome)} requires at least one issue with severity \"error\""
          )
          | findings
        ]
      else
        findings
      end

    if outcome == "success" and has_error_issue?(map) do
      [
        finding(
          :success_with_error_issue,
          "6",
          "a success envelope must not carry issues with severity \"error\""
        )
        | findings
      ]
    else
      findings
    end
  end

  defp needs_error_issue?("failure", batch?), do: not batch?
  defp needs_error_issue?("partial", _batch?), do: true
  defp needs_error_issue?(_outcome, _batch?), do: false

  defp check_severities(findings, map) do
    bad_severity? = issue_maps(map) |> Enum.any?(&(&1["severity"] not in @severities))

    if bad_severity? do
      [
        finding(
          :severity_enum,
          "7.1",
          "issue severities must be error, warning, notice, deprecation or trace"
        )
        | findings
      ]
    else
      findings
    end
  end

  defp check_timestamps(findings, map) do
    meta = map["meta"] || %{}
    request = meta["request"] || %{}
    cache = meta["cache"]

    candidates = [
      {"meta.request.received_at", request["received_at"]},
      {"meta.cache.stored_at", cache && cache["stored_at"]},
      {"meta.cache.expires_at", cache && cache["expires_at"]}
    ]

    bad =
      for {path, value} <- candidates,
          is_binary(value),
          not Regex.match?(@rfc3339_utc, value),
          do: path

    case bad do
      [] ->
        findings

      _ ->
        [
          finding(
            :timestamp_format,
            "3.5",
            "timestamps must be RFC 3339 UTC, e.g. 2026-12-16T07:37:00Z (offending: #{Enum.join(bad, ", ")})"
          )
          | findings
        ]
    end
  end

  defp check_snake_case(findings, map) do
    bad =
      map
      |> resource_maps()
      |> Enum.flat_map(&Map.keys/1)
      |> Enum.reject(&Regex.match?(@snake_case, &1))
      |> Enum.uniq()

    case bad do
      [] ->
        findings

      _ ->
        [
          finding(
            :snake_case_keys,
            "3.7",
            "resource field names must be snake_case (offending: #{Enum.join(bad, ", ")})"
          )
          | findings
        ]
    end
  end

  defp check_pii(findings, map) do
    if issue_maps(map) |> Enum.any?(&problem_has_pii?/1) do
      [
        finding(
          :pii_in_problem,
          "7.5",
          "problems must not carry personal data values: email-like raw strings in message, template or raw args are a section 7.5 violation (use a redacted or ref arg)"
        )
        | findings
      ]
    else
      findings
    end
  end

  # The problem objects of the envelope: top-level issues and, on a batch,
  # the issues of each batch item.
  defp issue_maps(map) do
    top = map |> Map.get("issues", []) |> List.wrap()

    nested =
      map
      |> Map.get("data", [])
      |> List.wrap()
      |> Enum.flat_map(fn
        item when is_map(item) -> item |> Map.get("issues", []) |> List.wrap()
        _ -> []
      end)

    top ++ nested
  end

  defp has_error_issue?(map) do
    issue_maps(map)
    |> Enum.any?(&(&1["severity"] == "error"))
  end

  defp problem_has_pii?(issue) do
    text_pii? =
      [issue["message"], issue["template"]]
      |> Enum.any?(&(is_binary(&1) and Regex.match?(@email, &1)))

    args_pii? =
      case issue["args"] do
        %{} = args ->
          Enum.any?(args, fn
            {_key, value} -> is_binary(value) and Regex.match?(@email, value)
          end)

        _ ->
          false
      end

    text_pii? or args_pii?
  end

  # The resource objects of the envelope: data itself, each list item, and
  # each batch item's data (batch items are recognized by index/outcome).
  defp resource_maps(nil), do: []
  defp resource_maps(items) when is_list(items), do: Enum.flat_map(items, &resource_maps/1)

  defp resource_maps(item) when is_map(item) do
    cond do
      Map.has_key?(item, "index") and Map.has_key?(item, "outcome") -> resource_maps(item["data"])
      true -> [item]
    end
  end

  defp resource_maps(_other), do: []

  defp finding(rule, section, message), do: %{rule: rule, section: section, message: message}
end
