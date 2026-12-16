defmodule NoizuApiCore.PlugTest do
  use ExUnit.Case, async: true

  import Plug.Conn
  import Plug.Test

  alias NoizuApiCore.{Build, Envelope, Meta, RequestMeta, Resource}
  alias NoizuApiCore.Plug.{Request, Render}

  @traceparent "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

  # -- NoizuApiCore.Plug.Request (SPEC.md section 12) -----------------------

  describe "Plug.Request identity" do
    test "a trusted caller with a valid short UUID keeps the id" do
      conn = conn(:get, "/") |> put_req_header("x-request-id", "7Xq9mPz2KcB4")
      conn = Request.call(conn, trusted: true)

      req = conn.assigns.api_core_request
      assert req.id == "7Xq9mPz2KcB4"
      assert req.parent_id == nil
    end

    test "an untrusted caller's id becomes parent_id and a fresh id is generated" do
      conn = conn(:get, "/") |> put_req_header("x-request-id", "7Xq9mPz2KcB4")
      conn = Request.call(conn, trusted: false)

      req = conn.assigns.api_core_request
      assert req.id != "7Xq9mPz2KcB4"
      assert Request.valid_id?(req.id)
      assert req.parent_id == "7Xq9mPz2KcB4"
    end

    test "a malformed caller id is dropped entirely — no parent_id (footnote 2)" do
      # Trusted and untrusted alike: a value failing the short-UUID format
      # never reaches meta or logs.
      conn = conn(:get, "/") |> put_req_header("x-request-id", "short id\nwith junk")
      conn = Request.call(conn, trusted: true)

      req = conn.assigns.api_core_request
      assert req.id != "short id\nwith junk"
      assert req.parent_id == nil

      conn = Request.call(conn(:get, "/") |> put_req_header("x-request-id", "abc"), [])
      assert conn.assigns.api_core_request.parent_id == nil
      assert Request.valid_id?(conn.assigns.api_core_request.id)
    end

    test "no header means a generated 12-char base62 id" do
      conn = Request.call(conn(:get, "/"), [])

      req = conn.assigns.api_core_request
      assert Request.valid_id?(req.id)
      assert req.parent_id == nil
      assert byte_size(req.id) == 12
      assert String.match?(req.id, ~r/^[A-Za-z0-9]{12}$/)
    end

    test "the :trusted fun and MFA forms are honored" do
      conn = conn(:get, "/") |> put_req_header("x-request-id", "7Xq9mPz2KcB4")

      conn = Request.call(conn, trusted: fn _c -> true end)
      assert conn.assigns.api_core_request.id == "7Xq9mPz2KcB4"

      conn = Request.call(conn, trusted: {__MODULE__, :always_true, []})
      assert conn.assigns.api_core_request.id == "7Xq9mPz2KcB4"

      conn = Request.call(conn, trusted: {__MODULE__, :always_false, []})
      assert conn.assigns.api_core_request.parent_id == "7Xq9mPz2KcB4"
    end

    test "X-Request-Reason is stripped of control chars and truncated at 128" do
      reason = String.duplicate("a", 200) <> "\n" <> String.duplicate("b", 10)
      conn = conn(:get, "/") |> put_req_header("x-request-reason", "\x01naughty\r" <> reason)
      conn = Request.call(conn, [])

      reason = conn.assigns.api_core_request.reason
      assert reason != nil
      assert byte_size(reason) == 128
      assert String.printable?(reason)
      refute reason =~ "\x01"
      refute reason =~ "\r"
    end

    test "X-Request-Device and X-Request-Session are sanitized the same way" do
      conn =
        conn(:get, "/")
        |> put_req_header("x-request-device", String.duplicate("d", 150))
        |> put_req_header("x-request-session", "\x00sess\x7fion")

      conn = Request.call(conn, [])
      req = conn.assigns.api_core_request

      assert byte_size(req.device_id) == 128
      assert req.session_id == "session"
    end

    test "absent optional headers stay nil" do
      conn = Request.call(conn(:get, "/"), [])
      req = conn.assigns.api_core_request

      assert req.reason == nil
      assert req.device_id == nil
      assert req.session_id == nil
    end
  end

  describe "Plug.Request traceparent" do
    test "a well-formed traceparent passes through and yields trace_id" do
      conn = conn(:get, "/") |> put_req_header("traceparent", @traceparent)
      conn = Request.call(conn, [])

      assert conn.assigns.api_core_traceparent == @traceparent
      assert conn.assigns.api_core_request.trace_id == "4bf92f3577b34da6a3ce929d0e0e4736"
    end

    test "an uppercase traceparent is accepted and emitted lowercase" do
      upper =
        String.replace(
          @traceparent,
          "4bf92f3577b34da6a3ce929d0e0e4736",
          String.upcase("4bf92f3577b34da6a3ce929d0e0e4736")
        )

      conn =
        conn(:get, "/")
        |> put_req_header("traceparent", upper)
        |> Request.call([])
        |> Plug.Conn.send_resp(200, "ok")

      assert conn.assigns.api_core_traceparent == String.downcase(upper)
      assert conn.assigns.api_core_request.trace_id == "4bf92f3577b34da6a3ce929d0e0e4736"
      assert map_resp_headers(conn)["traceparent"] == String.downcase(upper)
    end

    test "a malformed traceparent is replaced when generation is on" do
      conn = conn(:get, "/") |> put_req_header("traceparent", "zz-bad-bad-bad")
      conn = Request.call(conn, [])
      conn = Plug.Conn.send_resp(conn, 200, "ok")
      assert %{"traceparent" => tp} = map_resp_headers(conn)
      assert tp != "zz-bad-bad-bad"
      assert String.match?(tp, ~r|^00-[0-9a-f]{32}-[0-9a-f]{16}-01$|)
      assert conn.assigns.api_core_request.trace_id == String.split(tp, "-") |> Enum.at(1)
    end

    test "a missing traceparent is created by default and sent in the response" do
      conn = Request.call(conn(:get, "/"), [])
      conn = Plug.Conn.send_resp(conn, 200, "ok")

      assert %{"traceparent" => tp} = map_resp_headers(conn)
      assert String.match?(tp, ~r|^00-[0-9a-f]{32}-[0-9a-f]{16}-01$|)
      assert conn.assigns.api_core_request.trace_id != nil
    end

    test "generate_traceparent: false leaves no traceparent when absent" do
      conn = Request.call(conn(:get, "/"), generate_traceparent: false)

      assert conn.assigns.api_core_request.trace_id == nil
      assert map_resp_headers(conn)["traceparent"] == nil
    end

    test "generate_traceparent: false still passes a well-formed header through" do
      conn = conn(:get, "/") |> put_req_header("traceparent", @traceparent)
      conn = Request.call(conn, generate_traceparent: false)

      assert conn.assigns.api_core_traceparent == @traceparent
    end
  end

  describe "Plug.Request response headers" do
    test "the response X-Request-Id is the authority id, not the parent" do
      conn = conn(:get, "/") |> put_req_header("x-request-id", "7Xq9mPz2KcB4")
      conn = Request.call(conn, trusted: false)
      conn = Plug.Conn.send_resp(conn, 200, "ok")

      assert %{"x-request-id" => id} = map_resp_headers(conn)
      assert id == conn.assigns.api_core_request.id
      assert id != "7Xq9mPz2KcB4"
    end
  end

  # -- plug -> builder handoff ----------------------------------------------

  describe "fold into Build" do
    test "assigns fold into RequestMeta through Build.failure" do
      conn =
        conn(:get, "/")
        |> put_req_header("x-request-id", "7Xq9mPz2KcB4")
        |> put_req_header("traceparent", @traceparent)
        |> put_req_header("x-request-reason", "nightly-sync")

      conn = Request.call(conn, trusted: false)
      meta = fold_meta(conn)
      env = Build.failure("error", nil, status: 422, meta: meta, issues: [])

      assert env.meta.request.id == conn.assigns.api_core_request.id
      assert env.meta.request.parent_id == "7Xq9mPz2KcB4"
      assert env.meta.request.trace_id == "4bf92f3577b34da6a3ce929d0e0e4736"
      assert env.meta.request.reason == "nightly-sync"
      assert env.outcome == :failure
    end
  end

  # -- NoizuApiCore.Plug.Render (SPEC.md sections 9, 14, 14.3) --------------

  describe "Plug.Render envelope" do
    test "a full success envelope renders with status, body and headers" do
      conn =
        conn(:get, "/")
        |> Request.call(trusted: true)
        |> Render.render(success_envelope(), [])

      assert conn.status == 200
      assert map_resp_headers(conn)["content-type"] == "application/json"

      headers = map_resp_headers(conn)
      assert headers["content-language"] == "en"
      assert headers["etag"] == "\"v3\""
      assert headers["vary"] == "Accept, Accept-Language, Authorization"
      assert headers["x-request-id"] == conn.assigns.api_core_request.id
      refute headers["location"]
      refute headers["retry-after"]
      refute headers["deprecation"]

      json = Jason.decode!(conn.resp_body)
      assert json["outcome"] == "success"
      assert json["status"] == 200
      assert json["kind"] == "widget"
      assert json["data"]["ref"] == "w-1"
      # Section 12.4: the response header carries the id for the CURRENT
      # request; the body meta keeps the id baked in at build time (the
      # cached-body case).
      assert json["meta"]["request"]["id"] == "7Xq9mPz2KcB4"
    end

    test "the rendered body round-trips through Envelope.from_json" do
      conn = Render.render(conn(:get, "/"), success_envelope(), [])
      decoded = Envelope.from_json(Jason.decode!(conn.resp_body))

      assert decoded.outcome == :success
      assert decoded.data.ref == "w-1"
      assert decoded.meta.request.id == "7Xq9mPz2KcB4"
    end

    test "retry-after comes from the first issue carrying retry_after_s" do
      issues = [
        Build.new_problem("dependency.unavailable",
          message: "dependency down",
          retry_after_s: 30
        ),
        Build.new_problem("validation.too_long",
          message: "x",
          retry_after_s: 5
        )
      ]

      env = failure_envelope(503, issues)
      conn = Render.render(conn(:get, "/"), env, [])

      assert map_resp_headers(conn)["retry-after"] == "30"
    end

    test "deprecation header prefers opts and falls back to a deprecation issue arg" do
      dep =
        Build.new_problem("validation.too_long",
          message: "x",
          severity: :deprecation,
          args: %{"date" => "2026-06-01"}
        )

      conn =
        Render.render(conn(:get, "/"), failure_envelope(422, [dep]), deprecation: "2027-01-01")

      assert map_resp_headers(conn)["deprecation"] == "2027-01-01"

      conn = Render.render(conn(:get, "/"), failure_envelope(422, [dep]), [])
      assert map_resp_headers(conn)["deprecation"] == "2026-06-01"
    end

    test "location comes from opts" do
      conn = Render.render(conn(:get, "/"), success_envelope(), location: "/widgets/w-1")
      assert map_resp_headers(conn)["location"] == "/widgets/w-1"
    end

    test "rendering twice is idempotent" do
      conn =
        conn(:get, "/")
        |> Render.render(success_envelope(), [])
        |> Render.render(success_envelope(), [])

      assert map_resp_headers(conn)["vary"] == "Accept, Accept-Language, Authorization"
      assert map_resp_headers(conn)["etag"] == "\"v3\""
    end
  end

  describe "Plug.Render problem+json negotiation (section 14.3)" do
    test "Accept: application/problem+json alone renders one Problem object" do
      issue =
        Build.new_problem("validation.too_long",
          message: "name must be at most 64 characters",
          args: %{"field" => "name", "max" => 64},
          pointer: "/name"
        )

      env = failure_envelope(422, [issue])

      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/problem+json")
        |> Render.render(env, [])

      assert conn.status == 422
      assert map_resp_headers(conn)["content-type"] == "application/problem+json"
      assert map_resp_headers(conn)["vary"] == "Accept, Accept-Language, Authorization"
      assert map_resp_headers(conn)["x-request-id"] == "7Xq9mPz2KcB4"
      assert map_resp_headers(conn)["content-language"] == "en"

      json = Jason.decode!(conn.resp_body)
      assert json["type"] == "validation.too_long"
      assert json["code"] == "validation.too_long"
      assert json["category"] == "validation"
      assert json["severity"] == "error"
      assert json["status"] == 422
      assert json["title"] == "Invalid input"
      assert json["detail"] == json["message"]
      assert json["request_id"] == "7Xq9mPz2KcB4"
      assert Map.has_key?(json, "meta") == false
      refute json["pointer"] == nil
    end

    test "Accept with both media types renders the envelope" do
      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/json, application/problem+json")
        |> Render.render(failure_envelope(422, [error_issue()]), [])

      assert map_resp_headers(conn)["content-type"] == "application/json"
      assert Jason.decode!(conn.resp_body)["outcome"] == "failure"
    end

    test "Accept: problem+json plus application/json with parameters renders the envelope" do
      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/problem+json, application/json;charset=utf-8")
        |> Render.render(failure_envelope(422, [error_issue()]), [])

      assert map_resp_headers(conn)["content-type"] == "application/json"
      assert Jason.decode!(conn.resp_body)["outcome"] == "failure"
    end

    test "a success envelope with problem+json-only Accept still renders the envelope" do
      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/problem+json")
        |> Render.render(success_envelope(), [])

      assert map_resp_headers(conn)["content-type"] == "application/json"
      assert Jason.decode!(conn.resp_body)["outcome"] == "success"
    end

    test "a partial outcome with problem+json-only Accept still renders the envelope" do
      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/problem+json")
        |> Render.render(partial_envelope(), [])

      assert map_resp_headers(conn)["content-type"] == "application/json"
      assert Jason.decode!(conn.resp_body)["outcome"] == "partial"
    end

    test "a failure with no error-severity issue falls back to the envelope" do
      warn = Build.new_problem("validation.too_long", message: "x", severity: :warning)

      conn =
        conn(:get, "/")
        |> put_req_header("accept", "application/problem+json")
        |> Render.render(failure_envelope(422, [warn]), [])

      assert map_resp_headers(conn)["content-type"] == "application/json"
      assert Jason.decode!(conn.resp_body)["outcome"] == "failure"
    end
  end

  # -- helpers --------------------------------------------------------------

  def always_true(_conn), do: true
  def always_false(_conn), do: false

  defp map_resp_headers(conn) do
    Map.new(conn.resp_headers)
  end

  defp fold_meta(conn) do
    req = conn.assigns.api_core_request

    %Meta{
      request:
        struct!(
          RequestMeta,
          Map.merge(
            %{received_at: "2026-12-16T07:37:00Z", duration_ms: 12},
            Map.take(req, [:id, :parent_id, :trace_id, :reason, :device_id, :session_id])
          )
        ),
      cache: nil,
      api_version: "2026-12-01",
      locale: "en"
    }
  end

  defp meta do
    %Meta{
      request: %RequestMeta{
        id: "7Xq9mPz2KcB4",
        trace_id: "4bf92f3577b34da6a3ce929d0e0e4736",
        received_at: "2026-12-16T07:37:00Z",
        duration_ms: 12
      },
      cache: nil,
      api_version: "2026-12-01",
      locale: "en"
    }
  end

  defp success_envelope do
    Build.one(
      "widget",
      %Resource{kind: "widget", ref: "w-1", version: "v3", extra: %{"name" => "gear"}},
      meta()
    )
  end

  defp partial_envelope do
    Build.partial("widget", [%Resource{kind: "widget", ref: "w-1", version: "v1"}],
      meta: meta(),
      issues: [Build.new_problem("validation.too_long", message: "x", severity: :warning)]
    )
  end

  defp error_issue do
    Build.new_problem("validation.too_long",
      message: "name must be at most 64 characters",
      args: %{"field" => "name", "max" => 64},
      pointer: "/name"
    )
  end

  defp failure_envelope(status, issues) do
    Build.failure("error", nil, status: status, meta: meta(), issues: issues)
  end
end
