import {
  CommandInteraction,
  PermissionFlagsBits,
  REST,
  Routes,
  SlashCommandBuilder,
} from "discord.js";

import { CONFIG } from "../../config.ts";

const rest = new REST().setToken(CONFIG.TOKEN);

export default {
  data: new SlashCommandBuilder()
    .setName("delete-commands")
    .setDescription("Delete all commands and re-register them.")
    .setDefaultMemberPermissions(PermissionFlagsBits.Administrator),

  async execute(interaction: CommandInteraction) {
    await interaction.reply({
      content: "Deleting all commands..",
      ephemeral: true,
    });
    await rest.put(
      Routes.applicationGuildCommands(CONFIG.APP_ID, CONFIG.GUILD_ID),
      { body: [] },
    );
  },
};
