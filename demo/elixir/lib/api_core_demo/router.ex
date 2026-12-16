defmodule ApiCoreDemo.Router do
  @moduledoc "The shared `user` API (see demo/README.md)."
  use Plug.Builder

  import Plug.Conn

  alias ApiCoreDemo.Store
  alias NoizuApiCore.{BatchItem, Build, Cursor, ETag, Page, Resource}
  alias NoizuApiCore.Plug.{Render, Request}

  plug(Request)
  plug(:dispatch)

  @default_limit 20
  @max_limit 100
  # Contract 0.3 section 6: key from the environment, else a fixed dev key.
  @dev_key "api-core-demo-dev-key-0123456789abcdef"

  def dispatch(conn, _opts), do: route(conn, conn.method, conn.path_info)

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
    hash = Cursor.filter_hash(%{})

    with {:ok, params} <-
           params(
             Page.parse_params(conn.query_params,
               default_limit: @default_limit,
               max_limit: @max_limit
             )
           ),
         {:ok, offset} <- decode_offset(params.after, hash) do
      limit = params.limit
      page = Enum.slice(users, offset, limit)
      total = length(users)

      pagination = %Page{
        limit: limit,
        has_next: offset + limit < total,
        has_prev: offset > 0,
        next: if(offset + limit < total, do: cursor(users, offset + limit, hash)),
        prev: if(offset > 0, do: cursor(users, max(offset - limit, 0), hash)),
        self: cursor(users, offset, hash)
      }

      env =
        Build.list("user", Enum.map(page, &resource/1),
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

        if ETag.matches?(get_req_header(conn, "if-none-match"), res.version) do
          Render.not_modified(conn, res.version)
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
          env = Build.one("user", resource(user), meta(conn), status: 201)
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
      :ok -> Render.render(conn, Build.empty(meta(conn)))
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

    fail(conn, [problem], allow: String.split(allow, ", "))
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

  defp fail(conn, issues, render_opts \\ []) do
    env = Build.failure("error", nil, issues: issues, meta: meta(conn))
    Render.render(conn, env, render_opts)
  end

  defp meta(conn), do: Build.meta(conn, api_version: "2026-12-01")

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

  defp params({:ok, params}), do: {:ok, params}

  defp params({:error, _code}),
    do:
      {:error,
       malformed("limit must be an integer of at least 1, and after/before are exclusive",
         parameter: "limit"
       )}

  defp decode_offset(nil, _hash), do: {:ok, 0}

  defp decode_offset(token, hash) do
    case Cursor.decode(token, keys(), expected_hash: hash) do
      {:ok, %Cursor{k: [offset]}} when is_integer(offset) and offset >= 0 -> {:ok, offset}
      {:ok, _} -> {:error, Cursor.error_problem("request.invalid_cursor")}
      {:error, code} -> {:error, Cursor.error_problem(code)}
    end
  end

  # The cursor carries the offset as its sort key and the id of the row at
  # that offset (empty past the end).
  defp cursor(users, offset, hash) do
    id = users |> Enum.at(offset) |> then(&if(&1, do: &1.id, else: ""))
    Cursor.encode(%Cursor{d: :next, h: hash, id: id, k: [offset]}, hd(keys()))
  end

  defp keys, do: [System.get_env("API_CORE_DEMO_CURSOR_KEY") || @dev_key]
end
