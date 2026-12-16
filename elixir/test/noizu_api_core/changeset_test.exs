defmodule NoizuApiCore.ChangesetTest do
  use ExUnit.Case, async: true

  import Ecto.Changeset

  alias NoizuApiCore.{Build, Changeset, FallbackController}

  defmodule Item do
    use Ecto.Schema
    @primary_key false
    embedded_schema do
      field(:sku, :string)
    end

    def changeset(item, attrs),
      do:
        item |> cast(attrs, [:sku]) |> validate_required([:sku]) |> validate_length(:sku, max: 3)
  end

  defmodule Address do
    use Ecto.Schema
    @primary_key false
    embedded_schema do
      field(:city, :string)
    end

    def changeset(a, attrs), do: a |> cast(attrs, [:city]) |> validate_required([:city])
  end

  defmodule Order do
    use Ecto.Schema
    @primary_key false
    embedded_schema do
      field(:name, :string)
      field(:email, :string)
      field(:qty, :integer)
      field(:kind, :string)
      field(:code, :string)
      embeds_one(:address, Address)
      embeds_many(:items, Item)
    end

    def changeset(o, attrs) do
      o
      |> cast(attrs, [:name, :email, :qty, :kind, :code])
      |> validate_required([:name])
      |> validate_length(:name, min: 2, max: 10)
      |> validate_format(:email, ~r/@/)
      |> validate_number(:qty, greater_than: 0)
      |> validate_inclusion(:kind, ["a", "b"])
      |> validate_length(:code, is: 4)
      |> cast_embed(:address)
      |> cast_embed(:items)
    end
  end

  defp by_pointer(issues), do: Map.new(issues, &{&1.pointer, &1})

  test "maps each rule to its code and args" do
    attrs = %{
      "name" => "x",
      "email" => "nope",
      "qty" => 0,
      "kind" => "z",
      "code" => "ab"
    }

    issues = Order.changeset(%Order{}, attrs) |> Changeset.to_issues() |> by_pointer()

    assert issues["/name"].code == "validation.too_short"
    assert %{"field" => %{v: "name"}, "min" => %{v: 2}} = issues["/name"].args
    assert issues["/email"].code == "validation.format"
    assert issues["/qty"].code == "validation.out_of_range"
    assert issues["/kind"].code == "validation.invalid"
    assert issues["/code"].code == "validation.invalid"
    assert issues["/name"].message == "name must be at least 2 characters"
    assert issues["/email"].status == 422
  end

  test "required and too_long" do
    required = Order.changeset(%Order{}, %{}) |> Changeset.to_issues()

    assert [%{code: "validation.required", pointer: "/name", message: "name is required"}] =
             required

    long =
      Order.changeset(%Order{}, %{"name" => String.duplicate("a", 11)}) |> Changeset.to_issues()

    assert [%{code: "validation.too_long", args: %{"max" => %{v: 10}}}] = long
  end

  test "nested embeds and list embeds produce JSON pointers with indexes" do
    attrs = %{
      "name" => "ok",
      "address" => %{"city" => ""},
      "items" => [%{"sku" => "abc"}, %{"sku" => "abcdef"}, %{"sku" => "ab"}, %{"sku" => ""}]
    }

    issues = Order.changeset(%Order{}, attrs) |> Changeset.to_issues() |> by_pointer()

    assert Map.keys(issues) |> Enum.sort() == ["/address/city", "/items/1/sku", "/items/3/sku"]
    assert issues["/address/city"].code == "validation.required"
    assert issues["/address/city"].args["field"].v == "city"
    assert issues["/items/1/sku"].code == "validation.too_long"
    assert issues["/items/1/sku"].args["field"].v == "sku"
    assert issues["/items/3/sku"].code == "validation.required"
  end

  test "unique constraint maps to conflict.duplicate; pointer tokens are escaped" do
    cs =
      %Order{}
      |> change()
      |> add_error(:email, "has already been taken",
        constraint: :unique,
        constraint_name: "o_email_index"
      )
      |> add_error(:"a/b~c", "bad", validation: :format)

    issues = by_pointer(Changeset.to_issues(cs))
    assert issues["/email"].code == "conflict.duplicate"
    assert issues["/email"].status == 409
    assert issues["/a~1b~0c"].code == "validation.format"
    assert issues["/a~1b~0c"].args["field"].v == "a/b~c"
  end

  test "failure/2 and the fallback controller" do
    cs = Order.changeset(%Order{}, %{})
    conn = Plug.Test.conn(:get, "/") |> NoizuApiCore.Plug.Request.call([])

    env = Changeset.failure(cs, meta: Build.meta(conn, api_version: "v1"))
    assert env.outcome == :failure and env.status == 422 and env.data == nil
    assert [%{code: "validation.required"}] = env.issues

    out = FallbackController.call(conn, {:error, cs})
    assert out.status == 422
    assert [%{"pointer" => "/name"}] = Jason.decode!(out.resp_body)["issues"]
  end
end
