defmodule DdbmWeb.AdminComponents do
  @moduledoc "Stable UI workflows shared by admin and member-facing pages."

  use Phoenix.Component

  use Phoenix.VerifiedRoutes,
    endpoint: DdbmWeb.Endpoint,
    router: DdbmWeb.Router,
    statics: DdbmWeb.static_paths()

  attr :active, :atom, required: true
  attr :title, :string, required: true
  attr :subtitle, :string, required: true
  attr :icon, :string, required: true
  attr :max_width, :string, default: "max-w-7xl"
  slot :actions
  slot :inner_block, required: true

  def admin_shell(assigns) do
    ~H"""
    <div class="flex min-h-[calc(100vh-4rem)] bg-base-200">
      <aside class="w-64 bg-base-100 shadow-lg flex-shrink-0 hidden md:flex flex-col">
        <div class="p-6 border-b border-base-300">
          <h1 class="text-2xl font-bold text-base-content flex items-center gap-2">
            <span class="text-3xl">⚙️</span> Admin Panel
          </h1>
          <p class="text-sm text-base-content/60 mt-1">Server Management</p>
        </div>
        <nav class="flex-1 p-4 space-y-2" aria-label="Admin navigation">
          <.admin_nav_link active={@active == :streaming} navigate={~p"/admin"} icon="📺">
            Streaming
          </.admin_nav_link>
          <.admin_nav_link
            active={@active == :economy}
            navigate={~p"/admin/economy"}
            icon="🪙"
            id="economy-nav"
          >
            Coin Economy
          </.admin_nav_link>
          <.admin_nav_link
            active={@active == :betting}
            navigate={~p"/admin/betting"}
            icon="🎲"
            id="betting-admin-nav"
          >
            Betting
          </.admin_nav_link>
          <.admin_nav_link
            active={@active == :riot_links}
            navigate={~p"/admin/riot-links"}
            icon="🎮"
            id="riot-links-nav"
          >
            Riot Links
          </.admin_nav_link>
          <.admin_nav_link
            active={@active == :role_menus}
            navigate={~p"/admin/role-menus"}
            icon="🎭"
            id="role-menus-nav"
          >
            Role Menus
          </.admin_nav_link>
        </nav>
      </aside>

      <main class="flex-1 min-w-0">
        <div class="md:hidden bg-base-100 border-b border-base-300 px-4 py-2 overflow-x-auto">
          <nav class="flex gap-2 min-w-max" aria-label="Admin navigation">
            <.admin_mobile_link active={@active == :streaming} navigate={~p"/admin"}>
              Streaming
            </.admin_mobile_link>
            <.admin_mobile_link active={@active == :economy} navigate={~p"/admin/economy"}>
              Economy
            </.admin_mobile_link>
            <.admin_mobile_link active={@active == :betting} navigate={~p"/admin/betting"}>
              Betting
            </.admin_mobile_link>
            <.admin_mobile_link active={@active == :riot_links} navigate={~p"/admin/riot-links"}>
              Riot Links
            </.admin_mobile_link>
            <.admin_mobile_link active={@active == :role_menus} navigate={~p"/admin/role-menus"}>
              Role Menus
            </.admin_mobile_link>
          </nav>
        </div>
        <div class={[@max_width, "mx-auto px-4 sm:px-6 lg:px-8 py-8"]}>
          <header class="flex items-start justify-between gap-4 mb-8">
            <div>
              <h1 class="text-3xl font-bold text-base-content flex items-center gap-2">
                <span class="text-4xl">{@icon}</span> {@title}
              </h1>
              <p class="text-base-content/60 mt-1">{@subtitle}</p>
            </div>
            {render_slot(@actions)}
          </header>
          {render_slot(@inner_block)}
        </div>
      </main>
    </div>
    """
  end

  attr :id, :string, default: nil
  attr :active, :boolean, required: true
  attr :navigate, :string, required: true
  attr :icon, :string, required: true
  slot :inner_block, required: true

  defp admin_nav_link(assigns) do
    ~H"""
    <.link
      id={@id}
      navigate={@navigate}
      class={[
        "w-full px-4 py-3 rounded-lg font-medium transition-colors flex items-center gap-3",
        @active && "bg-primary text-primary-content shadow-md",
        !@active && "text-base-content hover:bg-base-200"
      ]}
    >
      <span class="text-xl">{@icon}</span><span>{render_slot(@inner_block)}</span>
    </.link>
    """
  end

  attr :active, :boolean, required: true
  attr :navigate, :string, required: true
  slot :inner_block, required: true

  defp admin_mobile_link(assigns) do
    ~H"""
    <.link
      navigate={@navigate}
      class={[
        "btn btn-sm",
        @active && "btn-primary",
        !@active && "btn-ghost"
      ]}
    >
      {render_slot(@inner_block)}
    </.link>
    """
  end

  attr :id, :string, required: true
  attr :query, :string, required: true
  attr :results, :any, required: true
  attr :selected, :any, default: nil
  attr :search_event, :string, required: true
  attr :select_event, :string, required: true
  attr :clear_event, :string, required: true
  attr :search_trigger, :atom, values: [:change, :keyup], default: :change
  attr :placeholder, :string, default: "Search Discord members"
  attr :label, :string, default: nil
  attr :clear_label, :string, default: "Clear"
  attr :show_results, :boolean, default: true
  attr :show_empty, :boolean, default: false
  attr :stream_results, :boolean, default: false
  attr :result_id, :any, default: nil
  attr :clear_id, :string, default: nil
  attr :class, :string, default: nil
  slot :selected_detail

  def member_picker(assigns) do
    ~H"""
    <div id={@id} class={[@class, "relative"]}>
      <form
        :if={is_nil(@selected)}
        id={"#{@id}-search-form"}
        phx-change={@search_trigger == :change && @search_event}
      >
        <label :if={@label} for={"#{@id}-search"} class="label">{@label}</label>
        <input
          id={"#{@id}-search"}
          type="search"
          name="query"
          value={@query}
          placeholder={@placeholder}
          class="input input-bordered w-full"
          autocomplete="off"
          phx-keyup={@search_trigger == :keyup && @search_event}
          phx-debounce="200"
        />
        <div
          :if={@stream_results || (@show_results && Enum.any?(@results))}
          id={"#{@id}-results"}
          phx-update={@stream_results && "stream"}
          class={[
            "absolute z-10 menu bg-base-100 rounded-box shadow-lg mt-1 w-full max-h-60 overflow-y-auto p-1",
            !@show_results && "hidden"
          ]}
        >
          <button
            :for={entry <- @results}
            id={member_result_id(entry, @result_id)}
            type="button"
            phx-click={@select_event}
            phx-value-member_id={member_from_entry(entry).discord_id}
            class="flex items-center gap-3 p-3 text-left hover:bg-base-200 rounded-lg"
          >
            <img
              src={member_from_entry(entry).avatar_url}
              alt=""
              class="size-9 rounded-full"
            />
            <span class="min-w-0">
              <span class="block font-medium truncate">{member_name(member_from_entry(entry))}</span>
              <span class="block text-xs opacity-60 truncate">
                @{member_from_entry(entry).username}
              </span>
            </span>
          </button>
        </div>
        <div
          :if={
            @show_empty && @show_results && !Enum.any?(@results) &&
              String.length(String.trim(@query)) >= 2
          }
          class="absolute z-10 bg-base-100 rounded-box shadow-lg mt-1 w-full p-3 text-center text-sm opacity-60"
        >
          No members found matching “{@query}”
        </div>
      </form>

      <div :if={@selected} id={"selected-#{@id}"} class="flex items-center gap-3">
        <img src={@selected.avatar_url} alt="" class="size-10 rounded-full" />
        <div class="flex-1 min-w-0">
          <div class="font-semibold truncate">{member_name(@selected)}</div>
          {render_slot(@selected_detail, @selected)}
        </div>
        <button id={@clear_id} type="button" phx-click={@clear_event} class="btn btn-ghost btn-sm">
          {@clear_label}
        </button>
      </div>
    </div>
    """
  end

  attr :label, :string, required: true
  attr :class, :any, default: nil

  def status_badge(assigns) do
    ~H"""
    <span class={["inline-flex items-center rounded-full px-2 py-1 text-xs font-bold", @class]}>
      {@label}
    </span>
    """
  end

  defp member_from_entry({_dom_id, member}), do: member
  defp member_from_entry(member), do: member

  defp member_result_id({dom_id, _member}, _result_id), do: dom_id
  defp member_result_id(member, result_id) when is_function(result_id, 1), do: result_id.(member)
  defp member_result_id(member, _result_id), do: "member-#{member.discord_id}"

  defp member_name(member), do: member.display_name || member.username
end
