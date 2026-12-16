defmodule ApiCoreDemo.Store do
  @moduledoc "In-memory user store (insertion ordered, reset on restart)."
  use Agent

  @alphabet ~c"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

  def start_link(_opts) do
    Agent.start_link(
      fn ->
        [
          user("u_8Hk2pQ1x", "Ada", "ada@example.com"),
          user("u_3Lm9zR2y", "Grace", "grace@example.com")
        ]
      end,
      name: __MODULE__
    )
  end

  def all, do: Agent.get(__MODULE__, & &1)

  def get(id), do: Enum.find(all(), &(&1.id == id))

  @doc "Insert unless the email is taken. Returns {:ok, user} | :duplicate."
  def create(name, email) do
    Agent.get_and_update(__MODULE__, fn users ->
      if Enum.any?(users, &(&1.email == email)) do
        {:duplicate, users}
      else
        u = user(new_id(), name, email)
        {{:ok, u}, users ++ [u]}
      end
    end)
  end

  @doc "Delete by id. Returns :ok | :not_found."
  def delete(id) do
    Agent.get_and_update(__MODULE__, fn users ->
      if Enum.any?(users, &(&1.id == id)),
        do: {:ok, Enum.reject(users, &(&1.id == id))},
        else: {:not_found, users}
    end)
  end

  defp user(id, name, email), do: %{id: id, name: name, email: email, version: "1"}

  defp new_id do
    suffix = for _ <- 1..8, into: "", do: <<Enum.random(@alphabet)>>
    "u_" <> suffix
  end
end
