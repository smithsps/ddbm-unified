import {
  ChatInputCommandInteraction,
  PermissionFlagsBits,
  SlashCommandBuilder,
} from "discord.js";
import { Token } from "../../models/tokens.ts";
import checkToken from "./check-token.ts";
import giveToken from "./give-token.ts";

export const TOKENS: Token[] = [
  {
    id: "streamer",
    name: "📺 Streamer token",
    plural: "📺 Streamer tokens",
    dayLimit: 2,
  },
  {
    id: "carry",
    name: "⚔️ Carry token",
    plural: "⚔️ Carry tokens",
    dayLimit: 3,
  },
];

export default {
  data: new SlashCommandBuilder()
    .setName("token")
    .setDescription("Give and recieve tokens from others.")
    .addSubcommand(giveToken.subCommand)
    .addSubcommand(checkToken.subCommand)
    .setDefaultMemberPermissions(PermissionFlagsBits.UseApplicationCommands),

  async execute(interaction: ChatInputCommandInteraction) {
    switch (interaction.options.getSubcommand()) {
      case "give": {
        await giveToken.execute(interaction);
        break;
      }
      case "check":
      default: {
        await checkToken.execute(interaction);
      }
    }
  },
};
