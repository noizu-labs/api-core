defmodule ApiCoreDemo.Router do
  @moduledoc "The shared `user` API (see demo/README.md)."
  use Plug.Builder

  import Plug.Conn

  alias ApiCoreDemo.Store
  alias NoizuApiCore.{Build, Meta, Page, RequestMeta, Resource, BatchItem}
  alias NoizuApiCore.Plug.{Render, Request}

  plug(Request)
  plug(:dispatch)

  @default_limit 20

  def dispatch(conn, _opts) do
    conn =
      assign(conn, :started_at, {System.monotonic_time(:millisecond), DateTime.utc_now()})

    route(conn, conn.method, conn.path_info)
  end

  # -- routes ----------------------------------------------------------------

  defp route(conn, "GET", ["users"]), do: list_users(conn)
  defp route(conn, "POST", ["users"]), do: create_user(conn)
  defp route(conn, _m, ["users"]), do: not_allowed(conn, "GET, POST")

  defp route(conn, "POST", ["users:batchCreate"]), do: batch_create(conn)
  defp route(conn, _m, ["users:batchCreate"]), do: not_allowed(conn, "POST")

  defp route(conn, "GET", ["users", id]), do: get_user(conn, id)
  defp route(conn, "DELETE", ["users", id]), do: delete_user(conn, id)
  defp route(conn, _m, ["users", _id]), do: not_allowed(conn, "GET, DELETE")

  defp route(conn, "GET", ["simulate", "unavailable"]) do
    problem =
      Build.new_problem("dependency.unavailable",
        message: "The upstream dependency is unavailable",
        retry_after_s: 30
      )

    fail(conn, [problem])
  end

  defp route(conn, _m, ["simulate", "unavailable"]), do: not_allowed(conn, "GET")
  defp route(conn, _m, _path), do: fail(conn, [not_found()])

  # -- handlers --------------------------------------------------------------

  defp list_users(conn) do
    conn = fetch_query_params(conn)
    users = Store.all()

    with {:ok, limit} <- parse_limit(conn.query_params["limit"]),
         {:ok, offset} <- parse_cursor(conn.query_params["after"]) do
      page = Enum.slice(users, offset, limit)
      total = length(users)

      pagination = %Page{
        limit: limit,
        has_next: offset + limit < total,
        has_prev: offset > 0,
        next: if(offset + limit < total, do: cursor(offset + limit)),
        prev: if(offset > 0, do: cursor(max(offset - limit, 0))),
        self: cursor(offset)
      }

      env =
        Build.list(Build.kind_for(:list, "user"), Enum.map(page, &resource/1),
          pagination: pagination,
          meta: meta(conn)
        )

      Render.render(conn, env)
    else
      {:error, problem} -> fail(conn, [problem])
    end
  end

  defp get_user(conn, id) do
    case Store.get(id) do
      nil ->
        fail(conn, [not_found()])

      user ->
        res = resource(user)
        etag = "\"" <> res.version <> "\""

        if etag in if_none_match(conn) do
          conn
          |> put_resp_header("etag", etag)
          |> send_resp(304, "")
        else
          Render.render(conn, Build.one("user", res, meta(conn)))
        end
    end
  end

  defp create_user(conn) do
    with {:ok, body} <- read_json(conn),
         [] <- validate(body) do
      case Store.create(body["name"], body["email"]) do
        {:ok, user} ->
          env = Build.one("user", resource(user), meta(conn)) |> Map.put(:status, 201)
          Render.render(conn, env, location: "/users/" <> user.id)

        :duplicate ->
          fail(conn, [duplicate()])
      end
    else
      {:error, problem} -> fail(conn, [problem])
      issues when is_list(issues) -> fail(conn, issues)
    end
  end

  defp delete_user(conn, id) do
    case Store.delete(id) do
      :ok -> Render.render(conn, Build.success("empty", nil, meta(conn)))
      :not_found -> fail(conn, [not_found()])
    end
  end

  defp batch_create(conn) do
    case read_json(conn) do
      {:ok, %{"items" => items}} when is_list(items) ->
        results =
          items
          |> Enum.with_index()
          |> Enum.map(fn {item, index} -> batch_item(item, index) end)

        Render.render(conn, Build.batch(results, meta(conn)))

      {:ok, _} ->
        fail(conn, [malformed("Body must be an object with an items array")])

      {:error, problem} ->
        fail(conn, [problem])
    end
  end

  defp batch_item(item, index) do
    issues = validate(item)

    result =
      if issues == [] do
        case Store.create(item["name"], item["email"]) do
          {:ok, user} -> {:ok, user}
          :duplicate -> {:error, [duplicate()]}
        end
      else
        {:error, issues}
      end

    case result do
      {:ok, user} ->
        %BatchItem{index: index, outcome: :success, status: 201, data: resource(user), issues: []}

      {:error, [first | _] = issues} ->
        %BatchItem{
          index: index,
          outcome: :failure,
          status: first.status,
          data: nil,
          issues: issues
        }
    end
  end

  # -- helpers ---------------------------------------------------------------

  defp not_allowed(conn, allow) do
    problem =
      Build.new_problem("request.method_not_allowed",
        message: "Method #{conn.method} is not allowed on this path",
        args: %{"allow" => allow}
      )

    conn |> put_resp_header("allow", allow) |> fail([problem])
  end

  defp not_found,
    do: Build.new_problem("not_found.resource", message: "The requested resource was not found")

  defp malformed(message, opts \\ []),
    do: Build.new_problem("request.malformed", [message: message] ++ opts)

  defp duplicate do
    Build.new_problem("conflict.duplicate",
      message: "A user with this email already exists",
      args: %{"field" => "email"},
      pointer: "/email"
    )
  end

  defp fail(conn, [first | _] = issues) do
    env = Build.failure("error", nil, status: first.status, issues: issues, meta: meta(conn))
    Render.render(conn, env)
  end

  defp meta(conn) do
    {t0, received} = conn.assigns.started_at
    req = conn.assigns.api_core_request

    %Meta{
      request: %RequestMeta{
        id: req.id,
        parent_id: req.parent_id,
        trace_id: req.trace_id,
        reason: req.reason,
        device_id: req.device_id,
        session_id: req.session_id,
        received_at: received |> DateTime.truncate(:millisecond) |> DateTime.to_iso8601(),
        duration_ms: System.monotonic_time(:millisecond) - t0
      },
      cache: nil,
      api_version: "2026-12-01",
      locale: "en"
    }
  end

  defp resource(u) do
    %Resource{
      kind: "user",
      ref: "ref.user." <> u.id,
      version: u.version,
      extra: %{"id" => u.id, "name" => u.name, "email" => u.email}
    }
  end

  defp read_json(conn) do
    case read_body(conn) do
      {:ok, raw, _conn} ->
        case Jason.decode(raw) do
          {:ok, %{} = map} -> {:ok, map}
          _ -> {:error, malformed("Request body is not valid JSON")}
        end

      _ ->
        {:error, malformed("Request body could not be read")}
    end
  end

  defp validate(%{} = body) do
    required =
      for field <- ["name", "email"], not present?(body[field]) do
        Build.new_problem("validation.required",
          message: "#{field} is required",
          args: %{"field" => field},
          pointer: "/" <> field
        )
      end

    cond do
      required != [] ->
        required

      String.length(body["name"]) > 64 ->
        [
          Build.new_problem("validation.too_long",
            message: "name must be at most 64 characters",
            args: %{"field" => "name", "max" => 64},
            pointer: "/name"
          )
        ]

      true ->
        []
    end
  end

  defp validate(_), do: validate(%{})

  defp present?(v), do: is_binary(v) and String.trim(v) != ""

  defp parse_limit(nil), do: {:ok, @default_limit}

  defp parse_limit(raw) do
    case Integer.parse(raw) do
      {n, ""} when n in 1..100 ->
        {:ok, n}

      _ ->
        {:error, malformed("limit must be an integer between 1 and 100", parameter: "limit")}
    end
  end

  defp parse_cursor(nil), do: {:ok, 0}

  defp parse_cursor("c1." <> b64) do
    with {:ok, json} <- Base.url_decode64(b64, padding: false),
         {:ok, %{"o" => o}} when is_integer(o) and o >= 0 <- Jason.decode(json) do
      {:ok, o}
    else
      _ -> {:error, bad_cursor()}
    end
  end

  defp parse_cursor(_), do: {:error, bad_cursor()}

  defp bad_cursor,
    do:
      Build.new_problem("request.invalid_cursor",
        message: "The after cursor is invalid",
        parameter: "after"
      )

  defp cursor(offset),
    do: "c1." <> Base.url_encode64(Jason.encode!(%{"o" => offset}), padding: false)

  defp if_none_match(conn) do
    conn
    |> get_req_header("if-none-match")
    |> Enum.flat_map(&String.split(&1, ","))
    |> Enum.map(&(&1 |> String.trim() |> String.replace_prefix("W/", "")))
  end
end
