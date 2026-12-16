defmodule ApiCoreDemo.Application do
  @moduledoc false
  use Application

  @impl true
  def start(_type, _args) do
    port = String.to_integer(System.get_env("PORT") || "4103")

    children = [
      ApiCoreDemo.Store,
      {Bandit, plug: ApiCoreDemo.Router, port: port}
    ]

    Supervisor.start_link(children, strategy: :one_for_one, name: ApiCoreDemo.Supervisor)
  end
end
