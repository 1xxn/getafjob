Invented mails for the reader and the assignment. All people, companies and addresses are made up; the domains of
applicant systems are real because the rules must know them.

dev.txt is what the rules were written with. heldout.txt was written before the rules, hard.txt after them; the
rules were corrected with both, so they guard against going back and measure nothing.
unseen.txt was written last and measured once before any correction: see TestUnseenMails.

Format: a mail starts with "=== <name> <kind>", then headers, an empty line and the text.
  From, Subject   as in the mail; Date is Tue, 5 Jan 2027 09:00 +0100 unless given
  App             the application it belongs to (see apps in mails_test.go), "?" when that is not certain, "-" for none
  Code, Link      what a waiting form needs
  Slots           proposed times, separated by ";" (local time, Europe/Berlin)
  Deadline        the day an answer or task is due
  HTML: yes       the text is the HTML part of the mail
