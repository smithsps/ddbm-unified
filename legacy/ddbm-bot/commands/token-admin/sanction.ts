import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { Transaction } from "../../models/tokens.ts";
import { format } from "jsr:@std/datetime";
import { DbTransactions } from "../../db/transactions.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("sanction").setDescription(
      "Stop a user from recieving tokens.",
    ).addUserOption((option) =>
      option.setName("user").setDescription(
        "The user receieving the token.",
      ).setRequired(true)
    ).addIntegerOption((option) =>
      option.setName("days").setDescription("The number of days to sanction.")
        .setMinValue(0).setRequired(true)
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const target_user = interaction.options.getUser("user");
    const target_days = interaction.options.getInteger("days");

    
  },
};
