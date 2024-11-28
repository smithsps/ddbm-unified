import {
  ChatInputCommandInteraction,
  PermissionFlagsBits,
  SlashCommandBuilder,
} from "discord.js";
import listTokens from "./list-tokens.ts";

export default {
  data: new SlashCommandBuilder()
    .setName("token-admin")
    .setDescription("Manage tokens for other users.")
    .addSubcommand(listTokens.subCommand)
    .setDefaultMemberPermissions(PermissionFlagsBits.Administrator),

  async execute(interaction: ChatInputCommandInteraction) {
    switch (interaction.options.getSubcommand()) {
      case "list": {
        await listTokens.execute(interaction);
        break;
      }
    }
  },
};
