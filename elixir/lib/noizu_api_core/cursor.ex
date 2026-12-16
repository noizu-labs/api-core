defmodule NoizuApiCore.Cursor do
  @moduledoc """
  The signed, opaque cursor codec, version 1 (SPEC.md section 11.3, contract
  0.3 section 1).

      token = "c1." <> b64url(payload_json) <> "." <> b64url(hmac_sha256(key, body))

  The payload is compact JSON with the keys in the fixed order `d, h, id, k`
  and `p` (only when pinned). Tokens minted here equal the cross-language
  vectors byte for byte.

      key = String.duplicate("k", 32)
      token = Cursor.encode(%Cursor{d: :next, h: Cursor.filter_hash(%{}), id: "u_1", k: ["Ada", 1]}, key)
      {:ok, cursor} = Cursor.decode(token, [key], expected_hash: Cursor.filter_hash(%{}))

  `decode/3` takes a key list for rotation: `keys[0]` signs (use it with
  `encode/2`), every key verifies.
  """

  alias NoizuApiCore.Error

  @enforce_keys [:d, :h, :id, :k]
  defstruct [:d, :h, :id, :k, :p]

  @type direction :: :next | :prev
  @type scalar :: String.t() | integer | boolean | nil
  @type t :: %__MODULE__{
          d: direction(),
          h: String.t(),
          id: String.t(),
          k: [scalar()],
          p: String.t() | nil
        }

  @prefix "c1."
  @max_token_bytes 2048
  @min_key_bytes 32
  @ignored_params ~w(after before limit anchor anchor_mode anchor_side anchor_at include)

  @invalid "request.invalid_cursor"
  @mismatch "request.cursor_mismatch"

  @doc """
  Mint a token signed with `key` (raw bytes, at least 32). Raises
  `ArgumentError` for a short key, a non-scalar sort key element (floats
  included: stringify them) or an invalid direction.
  """
  @spec encode(t(), binary) :: String.t()
  def encode(%__MODULE__{} = cursor, key) when is_binary(key) do
    check_key!(key)

    d =
      case cursor.d do
        d when d in [:next, "next"] ->
          "next"

        d when d in [:prev, "prev"] ->
          "prev"

        other ->
          raise ArgumentError, "cursor direction must be :next or :prev, got: #{inspect(other)}"
      end

    unless is_binary(cursor.h) and is_binary(cursor.id) and is_list(cursor.k) and
             Enum.all?(cursor.k, &scalar?/1) do
      raise ArgumentError,
            "cursor h and id must be strings and k a list of strings, integers, booleans or nil"
    end

    fields = [{"d", d}, {"h", cursor.h}, {"id", cursor.id}, {"k", cursor.k}]
    fields = if is_binary(cursor.p), do: fields ++ [{"p", cursor.p}], else: fields

    body = @prefix <> b64(Jason.encode!(Jason.OrderedObject.new(fields)))
    body <> "." <> b64(sign(key, body))
  end

  @doc """
  Verify and decode `token` against the ordered key list `keys`.

  opts: `:expected_hash` — the filter hash of the current request.

  Returns `{:ok, %Cursor{}}` or `{:error, code}` where `code` is
  `"request.invalid_cursor"` or `"request.cursor_mismatch"`. Use
  `error_problem/1` for the 400 Problem.
  """
  @spec decode(String.t(), [binary] | binary, keyword) :: {:ok, t()} | {:error, String.t()}
  def decode(token, keys, opts \\ [])

  def decode(token, key, opts) when is_binary(key), do: decode(token, [key], opts)

  def decode(token, keys, opts) when is_binary(token) and is_list(keys) do
    with :ok <- check_size(token),
         {:ok, payload, signature} <- split(token),
         :ok <- verify(@prefix <> payload, signature, keys),
         {:ok, cursor} <- parse_payload(payload) do
      case Keyword.get(opts, :expected_hash) do
        nil -> {:ok, cursor}
        hash when hash == cursor.h -> {:ok, cursor}
        _ -> {:error, @mismatch}
      end
    end
  end

  def decode(_token, _keys, _opts), do: {:error, @invalid}

  @doc "The 400 `NoizuApiCore.Problem` for a `decode/3` error code. Opts: `:parameter` (default `\"after\"`)."
  @spec error_problem(String.t(), keyword) :: NoizuApiCore.Problem.t()
  def error_problem(code, opts \\ []) when code in [@invalid, @mismatch] do
    problem = Error.to_problem(code)
    %{problem | parameter: Keyword.get(opts, :parameter, "after")}
  end

  @doc """
  The filter hash (section 1.3): SHA-256 over the sorted netstring pairs of
  the filter parameters, first 16 bytes, base64url. `params` maps a name to
  a list of values (a single string counts as a one-item list). Pagination
  parameters are dropped.
  """
  @spec filter_hash(%{optional(String.t() | atom) => String.t() | [String.t()]}) :: String.t()
  def filter_hash(params) when is_map(params) do
    params
    |> Enum.flat_map(fn {key, values} ->
      key = to_string(key)

      if key in @ignored_params do
        []
      else
        for value <- List.wrap(values), is_binary(value), do: {key, value}
      end
    end)
    |> Enum.sort()
    |> Enum.map(fn {k, v} -> netstring(k) <> netstring(v) end)
    |> IO.iodata_to_binary()
    |> then(&:crypto.hash(:sha256, &1))
    |> binary_part(0, 16)
    |> b64()
  end

  # -- internals -----------------------------------------------------------

  defp netstring(s), do: Integer.to_string(byte_size(s)) <> ":" <> s <> ","

  defp check_key!(key) do
    if byte_size(key) < @min_key_bytes do
      raise ArgumentError, "cursor signing key must be at least #{@min_key_bytes} bytes"
    end
  end

  defp sign(key, body), do: :crypto.mac(:hmac, :sha256, key, body)
  defp b64(bin), do: Base.url_encode64(bin, padding: false)

  defp scalar?(v), do: is_binary(v) or is_integer(v) or is_boolean(v) or is_nil(v)

  defp check_size(token) when byte_size(token) > @max_token_bytes, do: {:error, @invalid}
  defp check_size(_token), do: :ok

  defp split(@prefix <> rest) do
    case String.split(rest, ".") do
      [payload, signature] when payload != "" and signature != "" -> {:ok, payload, signature}
      _ -> {:error, @invalid}
    end
  end

  defp split(_token), do: {:error, @invalid}

  # Every key is tried (no early exit on the comparison itself).
  defp verify(body, signature, keys) do
    matched? =
      Enum.reduce(keys, false, fn key, acc ->
        valid_key? = is_binary(key) and byte_size(key) > 0
        ok = valid_key? and Plug.Crypto.secure_compare(b64(sign(key, body)), signature)
        acc or ok
      end)

    if matched?, do: :ok, else: {:error, @invalid}
  end

  defp parse_payload(payload) do
    with {:ok, json} <- Base.url_decode64(payload, padding: false),
         {:ok, %{} = map} <- Jason.decode(json),
         {:ok, d} <- direction(map["d"]),
         h when is_binary(h) <- map["h"],
         id when is_binary(id) <- map["id"],
         k when is_list(k) <- map["k"],
         true <- Enum.all?(k, &scalar?/1),
         p when is_nil(p) or is_binary(p) <- map["p"] do
      {:ok, %__MODULE__{d: d, h: h, id: id, k: k, p: p}}
    else
      _ -> {:error, @invalid}
    end
  end

  defp direction("next"), do: {:ok, :next}
  defp direction("prev"), do: {:ok, :prev}
  defp direction(_), do: :error
end
