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

  attr :label, :string, required: true
  attr :class, :any, default: nil

  def status_badge(assigns) do
    ~H"""
    <span class={["inline-flex items-center rounded-full px-2 py-1 text-xs font-bold", @class]}>
      {@label}
    </span>
    """
  end
end
