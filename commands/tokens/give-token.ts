import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { TOKENS } from "./tokens.ts";
import { KV, KvKeyArea } from "../../db.ts";
import { Transaction } from "../../models/tokens.ts";
import { notifyBotChannel, sleepAndDeleteReply } from "../helper/helper.ts";
import { LOG } from "../../logger.ts";
import {
  checkTokenRateLimit,
  incrementRateLimit,
} from "../helper/ratelimts.ts";
import { convertToUtc, getUtcNow } from "../helper/date.ts";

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
    const token = TOKENS.find((t) => t.id === tokenType);

    if (!token) {
      LOG().error("Failed to parse invalid token", tokenType);
      await interaction.reply({
        content: `Failed: Invalid token type..`,
        ephemeral: true,
      });

      await sleepAndDeleteReply(interaction, 2000);
      return;
    }

    const [check, currentUsed, tokenLimit, period] = await checkTokenRateLimit(
      token.id,
      interaction.user.id,
      token.limits,
    );
    if (!check) {
      LOG().info("Hit the rate limit", interaction.user.id, token);
      await interaction.reply({
        content:
          `You have already given your maximum of ${token.plural} ${period}. (${currentUsed}/${tokenLimit})`,
        ephemeral: true,
      });

      await sleepAndDeleteReply(interaction, 2000);
      return;
    }

    const transaction_id = crypto.randomUUID();

    const t: Transaction = {
      id: transaction_id,
      source: "SlashCommandGiveToken",
      user_id: target_user.id,
      sender_user_id: interaction.user.id,
      token: tokenType,
      amount: 1,
      createdAt: getUtcNow(),
    };

    const result = await KV.atomic().set([
      KvKeyArea.TRANSACTIONS,
      target_user.id,
      transaction_id,
    ], t)
      .commit();

    if (result.ok) {
      LOG().info("Successfully handled a transaction", t);
      await interaction.reply({
        content: `Gave a ${token.name} to ${target_user.toString()}`,
        ephemeral: true,
      });

      await notifyBotChannel(
        interaction.guild!,
        `<@${t.sender_user_id}> gave <@${t.user_id}> a ${token.name}!`,
      );
    } else {
      LOG().error("Unable to save transaction", t);
      await interaction.reply({
        content: "There was an unexpected error and your token was not given.",
        ephemeral: true,
      });
    }

    await sleepAndDeleteReply(interaction, 2000);
  },
};
