defmodule NoizuApiCore.ETag do
  @moduledoc """
  `If-None-Match` evaluation for conditional GETs (RFC 9110 section 13.1.2).
  """

  @doc """
  True when `if_none_match` (a header value, a list of header values, or
  `nil`) matches `version`. Handles `*`, comma-separated lists, the `W/` weak
  prefix and surrounding quotes on both sides (weak comparison).
  """
  @spec matches?(String.t() | [String.t()] | nil, String.t() | nil) :: boolean()
  def matches?(nil, _version), do: false
  def matches?(_header, nil), do: false

  def matches?(headers, version) when is_binary(version) do
    candidates =
      headers
      |> List.wrap()
      |> Enum.flat_map(&String.split(&1, ","))
      |> Enum.map(&normalize/1)
      |> Enum.reject(&(&1 == ""))

    "*" in candidates or normalize(version) in candidates
  end

  defp normalize(tag) do
    tag |> String.trim() |> String.replace_prefix("W/", "") |> String.trim("\"")
  end
end
