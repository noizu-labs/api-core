defmodule NoizuApiCore.V030Test do
  use ExUnit.Case, async: true

  import Plug.Conn
  import Plug.Test

  alias NoizuApiCore.{Build, Client, Context, Envelope, Error, FallbackController, Problem}
  alias NoizuApiCore.Plug.{Render, Request}

  @traceparent "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

  defp requested(path \\ "/users") do
    conn(:get, path) |> put_req_header("traceparent", @traceparent) |> Request.call([])
  end

  defp failure_env(conn, issues \\ []),
    do: Build.failure("error", nil, issues: issues, meta: Build.meta(conn, api_version: "v1"))

  # -- context, logger, propagation ------------------------------------------

  describe "context and propagation" do
    test "Plug.Request stores the identity and Logger metadata" do
      Context.clear()
      conn = requested()
      ctx = Context.get()

      assert ctx.request_id == conn.assigns.api_core_request.id
      assert ctx.trace_id == "4bf92f3577b34da6a3ce929d0e0e4736"
      assert ctx.traceparent == @traceparent
      assert ctx.parent_id == nil

      md = Logger.metadata()
      assert md[:request_id] == ctx.request_id
      assert md[:trace_id] == ctx.trace_id
      refute Keyword.has_key?(md, :parent_id)
    end

    test "parent_id appears in Logger metadata only when set, and does not go stale" do
      conn(:get, "/") |> put_req_header("x-request-id", "7Xq9mPz2KcB4") |> Request.call([])
      assert Logger.metadata()[:parent_id] == "7Xq9mPz2KcB4"
      conn(:get, "/") |> Request.call([])
      refute Keyword.has_key?(Logger.metadata(), :parent_id)
    end

    test "propagation_headers/0 uses the process context; same trace, new span, same flags" do
      conn = requested()
      headers = Client.propagation_headers()
      assert [{"x-request-id", id}, {"traceparent", tp}] = headers
      assert id == conn.assigns.api_core_request.id
      assert ["00", "4bf92f3577b34da6a3ce929d0e0e4736", span, "01"] = String.split(tp, "-")
      assert span =~ ~r/\A[0-9a-f]{16}\z/
      assert span != "00f067aa0ba902b7"
    end

    test "flags are copied from the incoming traceparent" do
      tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"

      [_, {"traceparent", out}] =
        Client.propagation_headers(%{
          request_id: "r",
          trace_id: "4bf92f3577b34da6a3ce929d0e0e4736",
          traceparent: tp
        })

      assert String.ends_with?(out, "-00")
    end

    test "no identity, no headers" do
      Context.clear()
      assert Client.propagation_headers() == []
      assert Client.propagation_headers(nil) == []
    end

    test "attach/1 adds the headers to a Req request and never overwrites caller headers" do
      requested()
      id = Context.get().request_id
      test_pid = self()

      plug = fn conn ->
        send(test_pid, {:headers, Map.new(conn.req_headers)})
        Plug.Conn.send_resp(conn, 200, "{}")
      end

      req = Req.new(plug: plug, url: "http://example.test/x") |> Client.attach()
      Req.get!(req)
      assert_received {:headers, h}
      assert h["x-request-id"] == id
      assert <<"00-4bf92f3577b34da6a3ce929d0e0e4736-", _::binary>> = h["traceparent"]

      Req.get!(Req.merge(req, headers: [{"x-request-id", "mine"}]))
      assert_received {:headers, h2}
      assert h2["x-request-id"] == "mine"
    end
  end

  # -- decode -----------------------------------------------------------------

  describe "Client.decode/3" do
    test "an envelope body decodes to an Envelope" do
      conn = requested()

      env =
        Build.one(
          "user",
          %NoizuApiCore.Resource{kind: "user", ref: "ref.user.1", version: "v1"},
          Build.meta(conn, api_version: "v1")
        )

      assert {:ok, %Envelope{outcome: :success, status: 200}} =
               Client.decode(200, [{"Content-Type", "application/json"}], Jason.encode!(env))
    end

    test "problem+json becomes a failure envelope" do
      body =
        Jason.encode!(%{
          "type" => "not_found.resource",
          "code" => "not_found.resource",
          "category" => "not_found",
          "severity" => "error",
          "status" => 404,
          "title" => "Resource not found",
          "message" => "gone",
          "args" => %{},
          "retryable" => false,
          "detail" => "gone",
          "request_id" => "7Xq9mPz2KcB4"
        })

      assert {:ok, %Envelope{} = env} =
               Client.decode(
                 404,
                 %{"content-type" => ["application/problem+json; charset=utf-8"]},
                 body
               )

      assert env.outcome == :failure and env.status == 404 and env.data == nil
      assert [%Problem{code: "not_found.resource", extra: extra}] = env.issues
      assert extra == %{}
      assert env.meta.request.id == "7Xq9mPz2KcB4"
    end

    test "errors" do
      assert Client.decode(200, [], "{nope") == {:error, :invalid_json}
      assert Client.decode(200, [], "{}") == {:error, :not_an_envelope}

      assert Client.decode(500, [{"content-type", "application/problem+json"}], "{}") ==
               {:error, :not_a_problem}
    end
  end

  # -- errors -----------------------------------------------------------------

  describe "NoizuApiCore.Error" do
    test "raise with a code, to_problem on every accepted shape" do
      err = assert_raise Error, fn -> raise Error, "not_found.resource" end
      assert err.problem.code == "not_found.resource" and err.problem.status == 404
      assert Error.to_problem(err) == err.problem

      custom = Error.new("conflict.duplicate", message: "taken", pointer: "/email")
      assert custom.problem.pointer == "/email" and custom.message == "taken"

      p = Build.new_problem("permission.denied", message: "no")
      assert Error.to_problem(p) == p
      assert Error.to_problem("rate_limit.exceeded").status == 429
      assert Error.to_problem(:not_found).code == "not_found.resource"
    end

    test "anything else is internal.error without leaking the term" do
      for term <- [
            :boom,
            {:secret, "hunter2"},
            "not.a.code",
            %RuntimeError{message: "db password x"},
            42
          ] do
        p = Error.to_problem(term)
        assert p.code == "internal.error" and p.status == 500
        refute inspect(p) =~ "hunter2"
        refute inspect(p) =~ "db password"
      end
    end
  end

  # -- fallback controller / controller / render options -----------------------

  describe "FallbackController" do
    defp body(conn), do: Jason.decode!(conn.resp_body)

    test "renders each error shape" do
      cases = [
        {{:error, :not_found}, 404, "not_found.resource"},
        {{:error, "permission.denied"}, 403, "permission.denied"},
        {{:error, Error.new("conflict.duplicate")}, 409, "conflict.duplicate"},
        {{:error, Build.new_problem("rate_limit.exceeded", message: "slow down")}, 429,
         "rate_limit.exceeded"},
        {{:error, {:weird, "secret"}}, 500, "internal.error"},
        {:something_else, 500, "internal.error"}
      ]

      for {input, status, code} <- cases do
        conn = FallbackController.call(requested(), input)
        assert conn.status == status
        assert [%{"code" => ^code}] = body(conn)["issues"]
        assert body(conn)["outcome"] == "failure"
        refute conn.resp_body =~ "secret"
      end
    end

    test "Controller.render_envelope/3 delegates to Render" do
      conn = requested()

      out =
        NoizuApiCore.Controller.render_envelope(
          conn,
          failure_env(conn, [Error.to_problem(:not_found)])
        )

      assert out.status == 404 and out.state == :sent
    end
  end

  describe "render options" do
    test "link: true builds Link from pagination on the request path" do
      conn = requested("/users?status=a")

      page = %NoizuApiCore.Page{
        limit: 2,
        has_next: true,
        has_prev: false,
        next: "c1.n",
        prev: nil,
        self: "c1.s"
      }

      env = Build.list("user", [], pagination: page, meta: Build.meta(conn, api_version: "v1"))

      out = Render.render(conn, env, link: true)

      assert get_resp_header(out, "link") == [
               ~s(</users?status=a&after=c1.n&limit=2>; rel="next")
             ]

      out2 = Render.render(requested(), env, link: "https://x.test/u")

      assert get_resp_header(out2, "link") == [
               ~s(<https://x.test/u?after=c1.n&limit=2>; rel="next")
             ]

      assert get_resp_header(Render.render(requested(), env), "link") == []
    end

    test "surrogate-key / cache-tag from a vtag list" do
      conn = requested()
      env = failure_env(conn)
      tags = ["user:42@v17", "org:7@v3", "user:42@v18"]

      assert get_resp_header(Render.render(conn, env, vtags: tags), "surrogate-key") == [
               "org:7 user:42"
             ]

      out = Render.render(requested(), env, vtags: tags, cdn_header: :cache_tag)
      assert get_resp_header(out, "cache-tag") == ["org:7,user:42"]
      assert get_resp_header(out, "surrogate-key") == []

      assert get_resp_header(Render.render(requested(), env), "surrogate-key") == []
    end
  end

  @doc false
  def forward(event, meas, meta, me) do
    # Tests run async in one VM: only forward events fired by the test process.
    if self() == me, do: send(me, {:telemetry, event, meas, meta})
  end

  # -- telemetry ----------------------------------------------------------------

  describe "telemetry" do
    setup do
      id = "v030-#{System.unique_integer([:positive])}"
      me = self()

      :telemetry.attach_many(
        id,
        [[:noizu_api_core, :request, :start], [:noizu_api_core, :request, :stop]],
        &__MODULE__.forward/4,
        me
      )

      on_exit(fn -> :telemetry.detach(id) end)
    end

    test "start from Plug.Request, stop once from Plug.Render" do
      conn = requested("/things/9")
      assert_receive {:telemetry, [:noizu_api_core, :request, :start], %{system_time: st}, start}
      assert is_integer(st)
      assert start.method == "GET" and start.path == "/things/9"
      assert start.request_id == conn.assigns.api_core_request.id
      assert start.trace_id == "4bf92f3577b34da6a3ce929d0e0e4736"
      assert start.parent_id == nil
      assert is_binary(start.received_at)

      problem = Error.to_problem(:not_found)
      conn = Render.render(conn, failure_env(conn, [problem]))
      conn = Render.render(conn, failure_env(conn, [problem]))
      assert conn.status == 404

      assert_receive {:telemetry, [:noizu_api_core, :request, :stop], %{duration: d}, stop}
      assert is_integer(d) and d >= 0
      assert stop.status == 404 and stop.outcome == :failure and stop.kind == "error"
      assert stop.codes == ["not_found.resource"]
      assert stop.request_id == start.request_id
      assert is_integer(stop.duration_ms)
      refute_receive {:telemetry, [:noizu_api_core, :request, :stop], _, _}, 50
    end

    test "no stop event when Plug.Request did not run" do
      conn = conn(:get, "/") |> assign(:api_core_request, nil)
      conn = %{conn | assigns: %{}}
      Render.render(conn, failure_env(requested(), []))
      refute_receive {:telemetry, [:noizu_api_core, :request, :stop], _, _}, 50
    end
  end
end
