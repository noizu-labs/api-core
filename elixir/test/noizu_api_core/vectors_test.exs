defmodule NoizuApiCore.VectorsTest do
  @moduledoc "Cross-language golden vectors (docs/contract-0.3.md sections 1 and 4)."
  use ExUnit.Case, async: true

  import Plug.Conn
  import Plug.Test

  alias NoizuApiCore.{Cache, Cursor, Page}

  @cursor_vectors "../fixtures/vectors/cursor.json" |> File.read!() |> Jason.decode!()
  @cache_vectors "../fixtures/vectors/cache.json" |> File.read!() |> Jason.decode!()

  defp to_cursor(%{"d" => d, "h" => h, "id" => id, "k" => k} = m),
    do: %Cursor{d: String.to_existing_atom(d), h: h, id: id, k: k, p: m["p"]}

  describe "cursor vectors" do
    test "filter_hash matches every vector" do
      for v <- @cursor_vectors["filter_hash"] do
        assert Cursor.filter_hash(v["params"]) == v["hash"], v["name"]
      end
    end

    test "encode mints byte-identical tokens and payload JSON" do
      assert @cursor_vectors["encode"] != []

      for v <- @cursor_vectors["encode"] do
        token = Cursor.encode(to_cursor(v["cursor"]), v["key"])
        assert token == v["token"], v["name"]

        [_c1, payload, _sig] = String.split(token, ".")
        assert Base.url_decode64!(payload, padding: false) == v["payload_json"], v["name"]
      end
    end

    test "decode matches every vector" do
      assert length(@cursor_vectors["decode"]) == 12

      for v <- @cursor_vectors["decode"] do
        opts = if v["expected_hash"], do: [expected_hash: v["expected_hash"]], else: []
        result = Cursor.decode(v["token"], v["keys"], opts)

        case v["result"] do
          "ok" -> assert result == {:ok, to_cursor(v["cursor"])}, v["name"]
          code -> assert result == {:error, code}, v["name"]
        end
      end
    end

    test "page_params match every vector" do
      assert length(@cursor_vectors["page_params"]) == 7

      for v <- @cursor_vectors["page_params"] do
        opts = [
          default_limit: v["opts"]["default_limit"],
          max_limit: v["opts"]["max_limit"]
        ]

        result = Page.parse_params(v["query"], opts)

        case v["error"] do
          nil ->
            r = v["result"]

            assert result == {:ok, %{limit: r["limit"], after: r["after"], before: r["before"]}},
                   v["name"]

          code ->
            assert result == {:error, code}, v["name"]
        end
      end
    end
  end

  describe "cursor edges" do
    @key String.duplicate("k", 32)

    test "rejects a key shorter than 32 bytes" do
      c = %Cursor{d: :next, h: "h", id: "i", k: []}
      assert_raise ArgumentError, fn -> Cursor.encode(c, "short") end
    end

    test "rejects float sort keys" do
      c = %Cursor{d: :next, h: "h", id: "i", k: [1.5]}
      assert_raise ArgumentError, fn -> Cursor.encode(c, @key) end
    end

    test "pinned anchor round-trips, key order d,h,id,k,p, non-ASCII unescaped" do
      c = %Cursor{d: :prev, h: "h", id: "ü/x", k: [true, nil, "é"], p: "anchor"}
      token = Cursor.encode(c, @key)
      [_, payload, _] = String.split(token, ".")

      assert Base.url_decode64!(payload, padding: false) ==
               ~s({"d":"prev","h":"h","id":"ü/x","k":[true,null,"é"],"p":"anchor"})

      assert Cursor.decode(token, [@key]) == {:ok, c}
    end

    test "error_problem is a 400 catalog problem" do
      p = Cursor.error_problem("request.invalid_cursor")
      assert p.status == 400 and p.code == "request.invalid_cursor" and p.parameter == "after"
    end
  end

  describe "link header" do
    test "next and prev, merged into existing query" do
      page = %Page{
        limit: 5,
        has_next: true,
        has_prev: true,
        next: "c1.n",
        prev: "c1.p",
        self: "c1.s"
      }

      assert Page.link_header("/users?status=a&after=old&limit=9", page) ==
               ~s(</users?status=a&after=c1.n&limit=5>; rel="next", ) <>
                 ~s(</users?status=a&before=c1.p&limit=5>; rel="prev")
    end

    test "nil when neither exists" do
      page = %Page{limit: 5, has_next: false, has_prev: false, next: nil, prev: nil, self: "c1.s"}
      assert Page.link_header("/users", page) == nil
    end
  end

  describe "cache vectors" do
    defp normalize(%NoizuApiCore.CacheMeta{} = meta),
      do: meta |> Jason.encode!() |> Jason.decode!()

    test "aggregate matches every vector" do
      assert length(@cache_vectors["aggregate"]) == 5

      for v <- @cache_vectors["aggregate"] do
        meta = Cache.aggregate(v["entries"], now: v["now"], vtags: v["vtags"])
        assert normalize(meta) == v["expect"], v["name"]
      end

      assert Cache.aggregate([], now: "2026-12-17T12:00:00Z") == nil
    end

    test "item_cache and with_item_cache" do
      [v | _] = @cache_vectors["aggregate"]
      [entry] = v["entries"]
      assert normalize(Cache.item_cache(entry, now: v["now"])) == v["expect"]

      [a, b] = Cache.with_item_cache([%{"id" => 1}, %{id: 2}], [entry, entry], now: v["now"])
      assert %NoizuApiCore.CacheMeta{status: "hit"} = a["_cache"]
      assert %NoizuApiCore.CacheMeta{} = b[:_cache]

      assert_raise ArgumentError, fn -> Cache.with_item_cache([%{}], [], []) end
    end

    test "diagnostics matches every vector" do
      assert length(@cache_vectors["diagnostics"]) == 7

      for v <- @cache_vectors["diagnostics"] do
        query =
          v["query"]
          |> Enum.flat_map(fn {k, vals} -> Enum.map(vals, &{k, &1}) end)
          |> URI.encode_query()

        conn =
          Enum.reduce(v["headers"], conn(:get, "/users?" <> query), fn {k, val}, c ->
            put_req_header(c, k, val)
          end)

        d = Cache.diagnostics(conn, allow_vtags: v["allow_vtags"])
        expect = v["expect"]

        assert %{
                 "items" => d.items,
                 "vtags" => d.vtags,
                 "bypass" => d.bypass,
                 "vary" => d.vary
               } == expect,
               v["name"]
      end
    end

    test "allow_bypass: false ignores no-cache" do
      conn = conn(:get, "/") |> put_req_header("cache-control", "no-cache")
      assert %{bypass: false, vary: []} = Cache.diagnostics(conn, allow_bypass: false)
    end

    test "vtags: format, parse, surrogate keys" do
      v = @cache_vectors["vtags"]

      for f <- v["format"],
          do:
            assert(
              Cache.format_vtag(f["entity"], f["id"], f["version_text"] || f["version"]) ==
                f["tag"]
            )

      for p <- v["parse_ok"] do
        assert Cache.parse_vtag(p["tag"]) ==
                 {:ok,
                  %{
                    entity: p["entity"],
                    id: p["id"],
                    version: p["version"] || String.to_float(p["version_text"]),
                    version_text: p["version_text"]
                  }}
      end

      for bad <- ["", "1.", ".5", "1.2.3", "1e5", "-1", " 1"],
          do: assert_raise(ArgumentError, fn -> Cache.format_vtag("a", "1", bad) end)

      for tag <- v["parse_error"],
          do: assert(Cache.parse_vtag(tag) == {:error, :invalid_vtag}, tag)

      sk = v["surrogate_keys"]
      assert Cache.surrogate_keys(sk["vtags"]) == String.split(sk["surrogate_key"], " ")
      assert Cache.cdn_header(sk["vtags"]) == {"surrogate-key", sk["surrogate_key"]}
      assert Cache.cdn_header(sk["vtags"], :cache_tag) == {"cache-tag", sk["cache_tag"]}
      assert Cache.cdn_header([]) == nil
    end
  end
end
