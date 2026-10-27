/* bergamot: the only script on the board pages.
   Clicking a post number inserts ">>N" into the comment box. */
function quote(id) {
	var box = document.getElementById("f-body");
	if (!box) { return true; }
	box.value += ">>" + id + "\n";
	box.focus();
	return false;
}
