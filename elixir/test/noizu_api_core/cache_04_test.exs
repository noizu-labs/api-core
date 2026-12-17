defmodule NoizuApiCore.Cache04Test do
  @moduledoc "api-core 0.4 fragment-aware caching (docs/contract-0.4.md), driven by fixtures/vectors/cache-0.4.json."
  use ExUnit.Case, async: true

  import Plug.Conn
  import Plug.Test

  alias NoizuApiCore.{Build, Cache, CacheMeta, Meta, RequestMeta, Resource}
  alias NoizuApiCore.Cache.{Config, Fragment, MemoryStore, Scope, Tag}
  alias NoizuApiCore.Plug.{Render, Request}

  @vectors "../fixtures/vectors/cache-0.4.json" |> File.read!() |> Jason.decode!()

  # -- fakes driven by a vector case's input --------------------------------

  defmodule Counters do
    @moduledoc false
    def start(input), do: Agent.start_link(fn -> %{input: input, calls: %{}, keys: nil} end)
    def input(pid), do: Agent.get(pid, & &1.input)

    def bump(pid, key),
      do: Agent.update(pid, &%{&1 | calls: Map.update(&1.calls, key, 1, fn n -> n + 1 end)})

    def calls(pid, key), do: Agent.get(pid, &Map.get(&1.calls, key, 0))
    def set_keys(pid, keys), do: Agent.update(pid, &%{&1 | keys: keys})
    def keys(pid), do: Agent.get(pid, & &1.keys)
  end

  defmodule FakeStore do
    @moduledoc false
    @behaviour NoizuApiCore.Cache.Store

    @impl true
    def get(_fragment, %{state: pid}) do
      Counters.bump(pid, :get)

      case Counters.input(pid)["get"] do
        "hit" -> {:hit, "cached-bytes", entry("hit")}
        "miss" -> :miss
        "error" -> {:error, :backend_down}
      end
    end

    @impl true
    def put(_fragment, "computed-json", %{state: pid}) do
      Counters.bump(pid, :put)

      case Counters.input(pid)["put"] do
        "ok" -> {:ok, entry("miss")}
        "error" -> {:error, :backend_down}
      end
    end

    def entry(status) do
      %{
        status: status,
        layer: "fake",
        stored_at: "2026-12-16T07:37:00Z",
        expires_at: nil,
        ttl_s: nil,
        invalidation: ["vtag"],
        origin_request_id: "origin",
        vtags: ["user:42@v1"]
      }
    end
  end

  defmodule FakeCodec do
    @moduledoc false
    @behaviour NoizuApiCore.Cache.Codec

    @impl true
    def encode(_value, _ctx), do: {:ok, "computed-json"}

    @impl true
    def decode(_bytes, %{state: pid}) do
      case Counters.input(pid)["decode"] do
        "ok" -> {:ok, "cached"}
        "error" -> {:error, :bad_bytes}
      end
    end
  end

  defmodule FakeInvalidator do
    @moduledoc false
    @behaviour NoizuApiCore.Cache.Invalidator

    @impl true
    def invalidate(_tags, %{state: pid}) do
      Counters.bump(pid, :invalidate)
      if Counters.input(pid)["invalidator"] == "error", do: {:error, :invalidator}, else: :ok
    end
  end

  defmodule FakePurger do
    @moduledoc false
    @behaviour NoizuApiCore.Cache.Purger

    @impl true
    def purge(keys, %{state: pid}) do
      Counters.bump(pid, :purge)
      Counters.set_keys(pid, keys)
      if Counters.input(pid)["purger"] == "error", do: {:error, :purger}, else: :ok
    end
  end

  defmodule FakeVersioned do
    @moduledoc false
    @behaviour NoizuApiCore.Cache.Versioned

    # Vtags whose sorted, unique digest is the revalidate_match vectors' etag.
    @impl true
    def versions(_fragment, _ctx), do: {:ok, ["user:42@v3", "org:7@v1", "user:42@v3"]}
  end

  # -- fetch vectors ----------------------------------------------------------

  describe "fetch vectors (section 4)" do
    for {case_, index} <- Enum.with_index(@vectors["fetch"]) do
      @case_ case_
      test "#{index}: #{case_["name"]}" do
        input = @case_["input"]
        expect = @case_["expect"]
        {:ok, pid} = Counters.start(input)

        stores = if input["store"], do: %{"" => {FakeStore, pid}}, else: %{}
        config = %Config{stores: stores, codec: {FakeCodec, pid}}

        conn =
          conn(:get, "/")
          |> then(
            &if(input["bypass"], do: put_req_header(&1, "cache-control", "no-cache"), else: &1)
          )

        scope = if input["scope"], do: Scope.new(config, conn)
        if scope && input["disabled"], do: Scope.disable(scope)

        compute = fn ->
          Counters.bump(pid, :compute)
          if input["compute"] == "ok", do: {:ok, "computed"}, else: {:error, :compute_failed}
        end

        result = Cache.fetch(%Fragment{name: "f", group: ""}, compute, scope: scope)

        case expect["result"] do
          "computed" -> assert result == {:ok, "computed"}
          "cached" -> assert result == {:ok, "cached"}
          "error" -> assert result == {:error, :compute_failed}
        end

        assert Counters.calls(pid, :compute) == expect["compute_calls"]
        assert Counters.calls(pid, :put) == expect["put_calls"]

        entries = if scope, do: Scope.entries(scope), else: []

        case expect["recorded_status"] do
          nil ->
            assert entries == []

          status ->
            assert [entry] = entries
            assert entry.status == status

            if expect["recorded_synthetic"] do
              assert entry.layer == "default"
              assert entry.vtags == []
              assert entry.invalidation == []
              assert entry.expires_at == nil
              assert entry.ttl_s == nil
              assert entry.origin_request_id == "unknown"
              assert {:ok, _, 0} = DateTime.from_iso8601(entry.stored_at)
            else
              assert entry.layer == "fake"
              assert entry.vtags == ["user:42@v1"]
            end
        end
      end
    end

    test "a raising compute is an error and is never cached" do
      {:ok, pid} = Counters.start(%{"get" => "miss", "put" => "ok", "decode" => "ok"})
      config = %Config{stores: %{"" => {FakeStore, pid}}, codec: {FakeCodec, pid}}
      scope = Scope.new(config, conn(:get, "/"))

      assert {:error, %RuntimeError{message: "boom"}} =
               Cache.fetch(%Fragment{name: "f"}, fn -> raise "boom" end, scope: scope)

      assert Counters.calls(pid, :put) == 0
      assert Scope.entries(scope) == []
    end

    test "a group selects its own store and names the synthetic layer" do
      {:ok, pid} = Counters.start(%{"get" => "error"})
      config = %Config{stores: %{"edge" => {FakeStore, pid}}, codec: {FakeCodec, pid}}
      scope = Scope.new(config, conn(:get, "/"))

      assert {:ok, 1} =
               Cache.fetch(%Fragment{name: "f", group: "edge"}, fn -> 1 end, scope: scope)

      assert [%{layer: "edge", status: "bypass"}] = Scope.entries(scope)
    end

    test "the pass-through config computes and records nothing" do
      scope = Scope.new(%Config{}, conn(:get, "/"))
      assert {:ok, 7} = Cache.fetch(%Fragment{name: "f"}, fn -> 7 end, scope: scope)
      assert Scope.entries(scope) == []
    end

    test "disable/0 and entries/0 use the process scope" do
      Cache.put_scope(Scope.new(%Config{stores: %{"" => {MemoryStore, start_store()}}}, nil))

      assert {:ok, 1} = Cache.fetch(Fragment.new("a"), fn -> 1 end)
      assert [%{status: "miss"}] = Cache.entries()
      Cache.disable()
      assert {:ok, 2} = Cache.fetch(Fragment.new("b"), fn -> 2 end)
      assert length(Cache.entries()) == 1
      Cache.clear_scope()
      assert Cache.entries() == []
    end
  end

  # -- invalidate vectors -----------------------------------------------------

  describe "invalidate vectors (section 5)" do
    for {case_, index} <- Enum.with_index(@vectors["invalidate"]) do
      @case_ case_
      test "#{index}: #{case_["name"]}" do
        input = @case_["input"]
        expect = @case_["expect"]
        {:ok, pid} = Counters.start(input)

        config = %Config{
          invalidator: if(input["invalidator"] != "none", do: {FakeInvalidator, pid}),
          purger: if(input["purger"] != "none", do: {FakePurger, pid})
        }

        scope = if input["scope"], do: Scope.new(config, nil)
        tags = for t <- input["tags"], do: Tag.new(t["entity"], t["id"])

        result = Cache.invalidate(tags, scope: scope)

        case expect["error"] do
          nil -> assert result == :ok
          "no_cache_scope" -> assert result == {:error, :no_cache_scope}
          other -> assert result == {:error, String.to_atom(other)}
        end

        assert Counters.calls(pid, :invalidate) == expect["invalidator_calls"]
        assert Counters.calls(pid, :purge) == expect["purge_calls"]
        assert Counters.keys(pid) == expect["purge_keys"]
      end
    end
  end

  # -- revalidate vectors -----------------------------------------------------

  describe "revalidate vectors (section 6)" do
    test "etag matches every vector" do
      for c <- @vectors["revalidate_etag"] do
        assert Cache.revalidate_etag(c["vtags"]) == c["etag"], c["name"]
      end
    end

    test "If-None-Match matching" do
      scope = Scope.new(%Config{stores: %{"" => FakeVersioned}}, nil)

      for c <- @vectors["revalidate_match"] do
        conn = conn(:get, "/") |> put_private(Cache.conn_key(), scope)

        conn =
          if c["if_none_match"],
            do: put_req_header(conn, "if-none-match", c["if_none_match"]),
            else: conn

        assert {etag, matched} = Cache.revalidate(conn, [Fragment.new("f")])
        assert etag == c["etag"], c["name"]
        assert matched == c["not_modified"], c["name"]
      end
    end

    test "revalidate over a MemoryStore follows tag versions" do
      {:ok, store} = MemoryStore.start_link()
      config = %Config{stores: %{"" => {MemoryStore, store}}, invalidator: {MemoryStore, store}}
      scope = Scope.new(config, nil)
      fragment = Fragment.new("f", tags: [{"user", 42}])
      conn = conn(:get, "/") |> put_private(Cache.conn_key(), scope)

      assert {etag, false} = Cache.revalidate(conn, [fragment])
      assert etag == Cache.revalidate_etag(["user:42@v1"])

      matching = put_req_header(conn, "if-none-match", etag)
      assert {^etag, true} = Cache.revalidate(matching, [fragment])

      :ok = Cache.invalidate([{"user", 42}], scope: scope)
      assert {new_etag, false} = Cache.revalidate(matching, [fragment])
      assert new_etag == Cache.revalidate_etag(["user:42@v2"])
    end

    test "no scope or a store without Versioned" do
      assert {"", false} = Cache.revalidate(conn(:get, "/"), [Fragment.new("f")])

      scope = Scope.new(%Config{stores: %{"" => {FakeStore, nil}}}, nil)
      conn = conn(:get, "/") |> put_private(Cache.conn_key(), scope)
      assert {"", false} = Cache.revalidate(conn, [Fragment.new("f")])
    end
  end

  # -- render vectors ---------------------------------------------------------

  describe "render vectors (section 7)" do
    for {case_, index} <- Enum.with_index(@vectors["render"]) do
      @case_ case_
      test "#{index}: #{case_["name"]}" do
        input = @case_["input"]
        expect = @case_["expect"]

        handler_cache = cache_meta("handler")
        option_cache = cache_meta("option")
        envelope = envelope(if(input["handler_meta"], do: handler_cache))

        opts =
          case input["option"] do
            "cache_meta" -> [cache_meta: option_cache]
            "no_cache_meta" -> [no_cache_meta: true]
            nil -> []
          end

        opts =
          case input["surrogate_option"] do
            "explicit" -> [vtags: ["org:9@v1"]] ++ opts
            "without" -> [no_surrogate_keys: true] ++ opts
            nil -> opts
          end

        conn = conn(:get, "/")

        conn =
          if input["scope"] do
            scope = Scope.new(%Config{}, conn)

            for _ <- List.duplicate(0, input["entries"]),
                do: Scope.record(scope, entry("user:42@v1"))

            put_private(conn, Cache.conn_key(), scope)
          else
            conn
          end

        conn = Render.render(conn, envelope, opts)
        body = Jason.decode!(conn.resp_body)
        cache = body["meta"]["cache"]

        case expect["meta_cache"] do
          "option" ->
            assert cache["origin_request_id"] == "option"

          "null" ->
            assert cache == nil

          "handler" ->
            assert cache["origin_request_id"] == "handler"

          "aggregate" ->
            assert cache["origin_request_id"] == "origin" and cache["status"] == "hit"

          "unchanged" ->
            assert cache == nil
        end

        expected_surrogate =
          case expect["surrogate"] do
            "auto" -> ["user:42"]
            "explicit" -> ["org:9"]
            "none" -> []
          end

        assert get_resp_header(conn, "surrogate-key") == expected_surrogate
      end
    end

    test "cache-tag style and Vary from the scope's diagnostics" do
      conn = conn(:get, "/") |> put_req_header("cache-control", "no-cache")
      scope = Scope.new(%Config{}, conn)
      Scope.record(scope, entry("user:42@v1"))

      conn =
        conn
        |> put_private(Cache.conn_key(), scope)
        |> Render.render(envelope(nil), cdn_header: :cache_tag)

      assert get_resp_header(conn, "cache-tag") == ["user:42"]
      assert [vary] = get_resp_header(conn, "vary")
      assert vary =~ "Cache-Control"
    end

    test "vtags are hidden from the body unless the policy allows and the client asks" do
      defmodule AllowVtags do
        @behaviour NoizuApiCore.Cache.Policy
        def allow_bypass(_conn, _ctx), do: true
        def allow_vtags(_conn, _ctx), do: true
      end

      render = fn config, query ->
        conn = conn(:get, "/" <> query)
        scope = Scope.new(config, conn)
        Scope.record(scope, entry("user:42@v1"))
        conn |> put_private(Cache.conn_key(), scope) |> Render.render(envelope(nil))
      end

      hidden = render.(%Config{}, "?include=cache.vtags")
      assert Jason.decode!(hidden.resp_body)["meta"]["cache"]["vtags"] == nil
      assert get_resp_header(hidden, "surrogate-key") == ["user:42"]

      shown = render.(%Config{policy: AllowVtags}, "?include=cache.vtags")
      assert Jason.decode!(shown.resp_body)["meta"]["cache"]["vtags"] == ["user:42@v1"]
    end
  end

  # -- MemoryStore end to end -------------------------------------------------

  describe "MemoryStore" do
    test "miss, hit, invalidate, miss with vtags v1 then v2, then meta.cache and Surrogate-Key" do
      {:ok, store} = MemoryStore.start_link(now: fn -> ~U[2026-12-16 07:37:00Z] end)
      target = {MemoryStore, store}
      config = %Config{stores: %{"" => target}, invalidator: target}
      fragment = Fragment.new("profile", tags: [{"user", 42}], ttl: 60)
      {:ok, counter} = Agent.start_link(fn -> 0 end)
      compute = fn -> {:ok, %{"n" => Agent.get_and_update(counter, &{&1 + 1, &1 + 1})}} end

      conn = conn(:get, "/") |> Request.call([]) |> NoizuApiCore.Plug.Cache.call(cache: config)

      assert {:ok, %{"n" => 1}} = Cache.fetch(fragment, compute)
      assert {:ok, %{"n" => 1}} = Cache.fetch(fragment, compute)

      assert [%{status: "miss", vtags: ["user:42@v1"]}, %{status: "hit", vtags: ["user:42@v1"]}] =
               Cache.entries()

      assert :ok = Cache.invalidate([{"user", 42}])
      assert {:ok, %{"n" => 2}} = Cache.fetch(fragment, compute)
      assert [_, _, %{status: "miss", vtags: ["user:42@v2"], layer: "memory"}] = Cache.entries()

      conn = Render.render(conn, envelope(nil))
      body = Jason.decode!(conn.resp_body)
      assert body["meta"]["cache"]["status"] == "partial"
      assert body["meta"]["cache"]["layer"] == "memory"
      assert body["meta"]["cache"]["invalidation"] == ["ttl", "vtag"]
      assert body["meta"]["cache"]["ttl_s"] == 60
      assert get_resp_header(conn, "surrogate-key") == ["user:42"]
    end

    test "the scope does not leak into the next request on the same process" do
      config = %Config{stores: %{"" => {MemoryStore, start_store()}}}
      conn = conn(:get, "/") |> Request.call([]) |> NoizuApiCore.Plug.Cache.call(cache: config)
      assert Cache.scope() != nil
      assert Cache.scope(conn) == Cache.scope()
      Render.render(conn, envelope(nil))
      assert Cache.scope() == nil
      assert {:error, :no_cache_scope} = Cache.invalidate([{"user", 1}])

      # A scope left behind (never sent) is replaced at the next plug entry.
      conn2 = NoizuApiCore.Plug.Cache.call(conn(:get, "/"), cache: config)

      conn3 =
        NoizuApiCore.Plug.Cache.call(conn(:get, "/"), cache: {__MODULE__, :config, [config]})

      assert Cache.scope(conn3) == Cache.scope()
      assert Cache.scope(conn2) != Cache.scope()
    end

    test "ttl expiry uses the injected clock" do
      {:ok, clock} = Agent.start_link(fn -> ~U[2026-12-16 07:37:00Z] end)
      {:ok, store} = MemoryStore.start_link(now: fn -> Agent.get(clock, & &1) end)
      scope = Scope.new(%Config{stores: %{"" => {MemoryStore, store}}}, nil)
      fragment = Fragment.new("f", ttl: 10)

      assert {:ok, 1} = Cache.fetch(fragment, fn -> 1 end, scope: scope)
      Agent.update(clock, &DateTime.add(&1, 9, :second))
      assert {:ok, 1} = Cache.fetch(fragment, fn -> 2 end, scope: scope)
      Agent.update(clock, &DateTime.add(&1, 1, :second))
      assert {:ok, 3} = Cache.fetch(fragment, fn -> 3 end, scope: scope)

      assert [
               %{status: "miss", expires_at: "2026-12-16T07:37:10Z", ttl_s: 10},
               %{status: "hit"},
               %{status: "miss"}
             ] =
               Scope.entries(scope)
    end

    test "tag order does not change the key" do
      {:ok, store} = MemoryStore.start_link()
      scope = Scope.new(%Config{stores: %{"" => {MemoryStore, store}}}, nil)
      a = Fragment.new("f", tags: [{"org", 7}, {"user", 42}])
      b = Fragment.new("f", tags: [{"user", 42}, {"org", 7}, {"user", 42}])

      assert {:ok, 1} = Cache.fetch(a, fn -> 1 end, scope: scope)
      assert {:ok, 1} = Cache.fetch(b, fn -> 2 end, scope: scope)
    end
  end

  describe "concurrency" do
    test "N concurrent fetches record N entries" do
      {:ok, store} = MemoryStore.start_link()
      scope = Scope.new(%Config{stores: %{"" => {MemoryStore, store}}}, nil)
      n = 50

      results =
        1..n
        |> Task.async_stream(
          fn i ->
            Cache.fetch(Fragment.new("f#{i}", tags: [{"user", i}]), fn -> i end, scope: scope)
          end,
          max_concurrency: n
        )
        |> Enum.map(fn {:ok, r} -> r end)

      assert length(results) == n
      assert length(Scope.entries(scope)) == n
    end

    test "MemoryStore invalidate is safe from concurrent callers" do
      {:ok, store} = MemoryStore.start_link()
      target = {MemoryStore, store}
      scope = Scope.new(%Config{stores: %{"" => target}, invalidator: target}, nil)
      n = 100

      1..n
      |> Task.async_stream(fn _ -> Cache.invalidate([{"user", 1}], scope: scope) end,
        max_concurrency: n
      )
      |> Enum.each(fn {:ok, r} -> assert r == :ok end)

      assert {:ok, ["user:1@v" <> v]} =
               MemoryStore.versions(Fragment.new("f", tags: [{"user", 1}]), %{state: store})

      assert v == Integer.to_string(n + 1)
    end
  end

  # -- helpers -----------------------------------------------------------------

  def config(config), do: config

  defp start_store do
    {:ok, store} = MemoryStore.start_link()
    store
  end

  defp entry(vtag) do
    %{
      status: "hit",
      layer: "fake",
      stored_at: "2026-12-16T07:37:00Z",
      expires_at: nil,
      ttl_s: nil,
      invalidation: [],
      origin_request_id: "origin",
      vtags: [vtag]
    }
  end

  defp cache_meta(origin) do
    %CacheMeta{
      status: "hit",
      layer: "x",
      stored_at: "2026-12-16T07:37:00Z",
      expires_at: nil,
      ttl_s: nil,
      age_s: 0,
      invalidation: [],
      origin_request_id: origin
    }
  end

  defp envelope(cache) do
    meta = %Meta{
      request: %RequestMeta{
        id: "7Xq9mPz2KcB4",
        trace_id: "4bf92f3577b34da6a3ce929d0e0e4736",
        received_at: "2026-12-16T07:37:00Z",
        duration_ms: 12
      },
      cache: cache,
      api_version: "2026-12-01",
      locale: "en"
    }

    Build.one("widget", %Resource{kind: "widget", ref: "w-1", version: "v3"}, meta)
  end
end
