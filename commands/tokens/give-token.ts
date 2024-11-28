import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { TOKENS } from "./tokens.ts";
import { KV } from "../../db.ts";
import { Transaction } from "../../models/tokens.ts";
import { CONFIG } from "../../config.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("give").setDescription("Gift a token to a user.")
      .addUserOption((option) =>
        option.setName("user").setDescription(
          "The user receieving the token.",
        ).setRequired(true)
      )
      .addStringOption((option) =>
        option.setName("token").setDescription(
          "The token type you're giving.",
        ).setRequired(true).addChoices(
          TOKENS.map((t) => ({ name: t.name, value: t.id })),
        )
      ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const target_user = interaction.options.getUser("user", true);

    if (target_user.equals(interaction.user)) {
      await interaction.reply({
        content: `You cannot give a token to yourself!`,
        ephemeral: true,
      });
      return;
    }

    const tokenType = interaction.options.getString("token", true);
    const tokenName = TOKENS.find((t) => t.id === tokenType)!.name;
    const transaction_id = crypto.randomUUID();

    const t: Transaction = {
      id: transaction_id,
      source: "SlashCommandGiveToken",
      user_id: target_user.id,
      sender_user_id: interaction.user.id,
      token: tokenType,
      amount: 1,
      createdAt: Date.now(),
    };

    const result = await KV.atomic().set([
      "transactions",
      target_user.id,
      transaction_id,
    ], t)
      .commit();

    if (result.ok) {
      await interaction.reply({
        content: `Gave a ${tokenName} to ${target_user.toString()}`,
        ephemeral: true,
      });
      if (target_user.id != CONFIG.DISCORD_USER_ID) {
        await target_user.send(
          `${interaction.user.toString()} sent you a ${tokenName}`,
        );
      }
    } else {
      await interaction.reply({
        content: "There was an unexpected error and your token was not given.",
        ephemeral: true,
      });
    }

    await sleepAndDeleteReply(interaction, 2000);
  },
};
