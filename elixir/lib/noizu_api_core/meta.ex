defmodule NoizuApiCore.RequestMeta do
  @moduledoc """
  Request identity for log collation and tracing (SPEC.md section 12,
  section 15 `RequestMeta`). Optional members are omitted from the JSON when
  `nil`; `id`, `received_at` and `duration_ms` always encode.
  """

  @enforce_keys [:id, :received_at, :duration_ms]

  defstruct id: nil,
            parent_id: nil,
            trace_id: nil,
            reason: nil,
            device_id: nil,
            session_id: nil,
            received_at: nil,
            duration_ms: nil

  @type t :: %__MODULE__{
          id: String.t(),
          parent_id: String.t() | nil,
          trace_id: String.t() | nil,
          reason: String.t() | nil,
          device_id: String.t() | nil,
          session_id: String.t() | nil,
          received_at: String.t(),
          duration_ms: non_neg_integer()
        }

  @doc "Decode RequestMeta from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      id: json["id"],
      parent_id: json["parent_id"],
      trace_id: json["trace_id"],
      reason: json["reason"],
      device_id: json["device_id"],
      session_id: json["session_id"],
      received_at: json["received_at"],
      duration_ms: json["duration_ms"]
    }
  end
end

defimpl Jason.Encoder, for: NoizuApiCore.RequestMeta do
  def encode(%NoizuApiCore.RequestMeta{} = request, opts) do
    base = %{
      "id" => request.id,
      "received_at" => request.received_at,
      "duration_ms" => request.duration_ms
    }

    optional =
      for {k, v} <- [
            {"parent_id", request.parent_id},
            {"trace_id", request.trace_id},
            {"reason", request.reason},
            {"device_id", request.device_id},
            {"session_id", request.session_id}
          ],
          v != nil,
          into: %{},
          do: {k, v}

    Jason.Encoder.Map.encode(Map.merge(base, optional), opts)
  end
end

defmodule NoizuApiCore.CacheMeta do
  @moduledoc """
  Application cache data (SPEC.md section 13, section 15 `CacheMeta`).
  `vtags` is optional: it is omitted from the JSON when `nil` (SPEC.md 13.2:
  send vtags only on request).
  """

  @enforce_keys [
    :status,
    :layer,
    :stored_at,
    :expires_at,
    :ttl_s,
    :age_s,
    :invalidation,
    :origin_request_id
  ]

  defstruct status: nil,
            layer: nil,
            stored_at: nil,
            expires_at: nil,
            ttl_s: nil,
            age_s: nil,
            invalidation: [],
            origin_request_id: nil,
            vtags: nil

  @type t :: %__MODULE__{
          status: String.t(),
          layer: String.t(),
          stored_at: String.t(),
          expires_at: String.t() | nil,
          ttl_s: non_neg_integer() | nil,
          age_s: non_neg_integer(),
          invalidation: [String.t()],
          origin_request_id: String.t(),
          vtags: [String.t()] | nil
        }

  @doc "Decode CacheMeta from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      status: json["status"],
      layer: json["layer"],
      stored_at: json["stored_at"],
      expires_at: json["expires_at"],
      ttl_s: json["ttl_s"],
      age_s: json["age_s"],
      invalidation: json["invalidation"] || [],
      origin_request_id: json["origin_request_id"],
      vtags: json["vtags"]
    }
  end
end

defimpl Jason.Encoder, for: NoizuApiCore.CacheMeta do
  def encode(%NoizuApiCore.CacheMeta{} = cache, opts) do
    base = %{
      "status" => cache.status,
      "layer" => cache.layer,
      "stored_at" => cache.stored_at,
      "expires_at" => cache.expires_at,
      "ttl_s" => cache.ttl_s,
      "age_s" => cache.age_s,
      "invalidation" => cache.invalidation,
      "origin_request_id" => cache.origin_request_id
    }

    base =
      if cache.vtags == nil do
        base
      else
        Map.put(base, "vtags", cache.vtags)
      end

    Jason.Encoder.Map.encode(base, opts)
  end
end

defmodule NoizuApiCore.Meta do
  @moduledoc """
  Request, cache and version data. It is in all responses with a body
  (SPEC.md section 4.2, section 15 `Meta`). All four fields always encode;
  an unused cache is `null`.
  """

  @derive {Jason.Encoder, []}

  @enforce_keys [:request, :cache, :api_version, :locale]

  defstruct [:request, :cache, :api_version, :locale]

  @type t :: %__MODULE__{
          request: NoizuApiCore.RequestMeta.t(),
          cache: NoizuApiCore.CacheMeta.t() | nil,
          api_version: String.t(),
          locale: String.t()
        }

  @doc "Decode Meta from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      request: NoizuApiCore.RequestMeta.from_json(json["request"] || %{}),
      cache: decode_cache(json["cache"]),
      api_version: json["api_version"],
      locale: json["locale"]
    }
  end

  defp decode_cache(nil), do: nil
  defp decode_cache(%{} = cache), do: NoizuApiCore.CacheMeta.from_json(cache)
  defp decode_cache(other), do: other
end
