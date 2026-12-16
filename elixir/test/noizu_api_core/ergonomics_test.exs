defmodule NoizuApiCore.ErgonomicsTest do
  use ExUnit.Case, async: true

  import Plug.Conn
  import Plug.Test

  alias NoizuApiCore.{BatchItem, Build, ETag, Resource}
  alias NoizuApiCore.Plug.{Render, Request}

  defp meta(conn \\ nil) do
    conn = conn || conn(:get, "/") |> Request.call([])
    Build.meta(conn, api_version: "2026-12-01")
  end

  defp item(index, data) do
    %BatchItem{index: index, outcome: :success, status: 201, data: data, issues: []}
  end

  defp res(kind), do: %Resource{kind: kind, ref: "ref.#{kind}.1", version: "1"}

  describe "A. success status override" do
    test "one/success default to 200 and accept :status" do
      assert Build.one("user", res("user"), meta()).status == 200
      assert Build.one("user", res("user"), meta(), status: 201).status == 201
      assert Build.success("user", res("user"), meta(), status: 202).status == 202
      assert Build.success("user", res("user"), meta()).status == 200
    end
  end

  describe "B. empty" do
    test "empty envelope shape" do
      env = Build.empty(meta())
      assert env.outcome == :success
      assert env.status == 200
      assert env.kind == "empty"
      assert env.data == nil
      assert env.pagination == nil
      assert env.issues == []
      assert %{"data" => nil, "kind" => "empty"} = env |> Jason.encode!() |> Jason.decode!()
    end
  end

  describe "C. not modified" do
    test "304 has no body, no content-type, and the etag/request-id/vary headers" do
      conn = conn(:get, "/users/1") |> Request.call([])
      conn = Render.not_modified(conn, "v3")

      assert conn.status == 304
      assert conn.resp_body == ""
      assert get_resp_header(conn, "etag") == ["\"v3\""]
      assert get_resp_header(conn, "vary") == ["Accept, Accept-Language, Authorization"]
      assert get_resp_header(conn, "x-request-id") == [conn.assigns.api_core_request.id]
      assert get_resp_header(conn, "content-type") == []
    end

    test "an already quoted etag is not double quoted" do
      conn = conn(:get, "/") |> Render.not_modified("\"v3\"")
      assert get_resp_header(conn, "etag") == ["\"v3\""]
    end

    test "ETag.matches?/2" do
      assert ETag.matches?("\"v1\"", "v1")
      assert ETag.matches?("W/\"v1\"", "v1")
      assert ETag.matches?("\"a\", W/\"v1\" , \"b\"", "v1")
      assert ETag.matches?("*", "v1")
      assert ETag.matches?(["\"x\"", "\"v1\""], "v1")
      assert ETag.matches?("v1", "v1")
      refute ETag.matches?("\"v2\"", "v1")
      refute ETag.matches?(nil, "v1")
      refute ETag.matches?("", "v1")
    end
  end

  describe "D. meta from request" do
    test "maps identity, timestamps, version and locale" do
      conn =
        conn(:get, "/")
        |> put_req_header("x-request-reason", "audit")
        |> put_req_header("x-request-device", "dev-1")
        |> put_req_header("x-request-session", "sess-1")
        |> Request.call([])

      Process.sleep(5)
      m = Build.meta(conn, api_version: "2026-12-01")
      req = conn.assigns.api_core_request

      assert m.request.id == req.id
      assert m.request.parent_id == req.parent_id
      assert m.request.trace_id == req.trace_id
      assert m.request.reason == "audit"
      assert m.request.device_id == "dev-1"
      assert m.request.session_id == "sess-1"
      assert m.request.received_at =~ ~r/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/
      assert m.request.duration_ms >= 5
      assert m.api_version == "2026-12-01"
      assert m.locale == "en"
      assert m.cache == nil
      assert Build.meta(conn, api_version: "v", locale: "fr").locale == "fr"
    end

    test "api_version is required" do
      assert_raise KeyError, fn -> Build.meta(conn(:get, "/") |> Request.call([]), []) end
    end

    test "the Request plug records received_at and a monotonic start" do
      conn = conn(:get, "/") |> Request.call([])
      assert %DateTime{} = conn.assigns.api_core_received_at
      assert is_integer(conn.assigns.api_core_started_at)
    end
  end

  describe "E. kind wrapping" do
    test "list wraps bare kinds and passes wrapped ones through" do
      for {given, want} <- [
            {"user", "list<user>"},
            {"list<user>", "list<user>"},
            {"list<any>", "list<any>"}
          ] do
        assert Build.list(given, [], meta: meta()).kind == want
      end
    end

    test "batch wraps an explicit kind and passes wrapped ones through" do
      assert Build.batch([], meta(), kind: "user").kind == "batch<user>"
      assert Build.batch([], meta(), kind: "batch<user>").kind == "batch<user>"
    end
  end

  describe "F. batch kind derivation (all non-nil items)" do
    test "uses the first item with non-nil data" do
      failed = %BatchItem{index: 0, outcome: :failure, status: 409, data: nil, issues: []}
      env = Build.batch([failed, item(1, res("user"))], meta())
      assert env.kind == "batch<user>"
    end

    test "mixed kinds give a sorted comma union" do
      env = Build.batch([item(0, res("user")), item(1, res("car")), item(2, res("user"))], meta())
      assert env.kind == "batch<car,user>"
    end

    test "no data at all falls back to batch<any>" do
      failed = %BatchItem{index: 0, outcome: :failure, status: 409, data: nil, issues: []}
      assert Build.batch([failed], meta()).kind == "batch<any>"
      assert Build.batch([], meta()).kind == "batch<any>"
    end
  end

  describe "G. failure status" do
    defp problem(code, opts \\ []), do: Build.new_problem(code, [message: "m"] ++ opts)

    test "defaults to the first error issue's status, else 500" do
      m = meta()
      warn = problem("not_found.resource", severity: :warning, status: 299)
      err = problem("conflict.duplicate")

      assert Build.failure("error", nil, issues: [err], meta: m).status == err.status
      assert Build.failure("error", nil, issues: [warn, err], meta: m).status == err.status
      assert Build.failure("error", nil, issues: [], meta: m).status == 500
      assert Build.failure("error", nil, issues: [warn], meta: m).status == 500
      assert Build.failure("error", nil, issues: [err], meta: m, status: 418).status == 418
    end
  end

  describe "H. Allow header" do
    test ":allow renders a comma separated header on envelope and problem paths" do
      issue = problem("request.method_not_allowed")
      env = Build.failure("error", nil, issues: [issue], meta: meta())

      conn = conn(:post, "/") |> Render.render(env, allow: ["GET", "POST"])
      assert get_resp_header(conn, "allow") == ["GET, POST"]

      conn =
        conn(:post, "/")
        |> put_req_header("accept", "application/problem+json")
        |> Render.render(env, allow: ["GET"])

      assert get_resp_header(conn, "allow") == ["GET"]

      conn = conn(:post, "/") |> Render.render(env)
      assert get_resp_header(conn, "allow") == []
    end
  end
end
