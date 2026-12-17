defmodule NoizuApiCore.Cache.Codec do
  @moduledoc """
  Value to bytes and back (contract 0.4 section 2). The default is
  `NoizuApiCore.Cache.JsonCodec`. `ctx` as in `NoizuApiCore.Cache.Store`.
  """

  @callback encode(term, NoizuApiCore.Cache.Store.ctx()) :: {:ok, binary} | {:error, term}
  @callback decode(binary, NoizuApiCore.Cache.Store.ctx()) :: {:ok, term} | {:error, term}
end

defmodule NoizuApiCore.Cache.JsonCodec do
  @moduledoc "Default codec: `Jason`. Decoded maps have string keys."

  @behaviour NoizuApiCore.Cache.Codec

  @impl true
  def encode(value, _ctx) do
    {:ok, Jason.encode!(value)}
  rescue
    e -> {:error, e}
  end

  @impl true
  def decode(binary, _ctx) do
    case Jason.decode(binary) do
      {:ok, value} -> {:ok, value}
      {:error, e} -> {:error, e}
    end
  end
end
